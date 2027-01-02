package desk_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// quoteField adds a file field to the hardware type: up to three files, one at least for a
// change.
var quoteField = [3]string{"types.yaml",
	"      - {key: delivery_site, kind: text, share_with_provider: true, label: {en: Delivery site, fr: Site de livraison}}\n",
	"      - {key: delivery_site, kind: text, share_with_provider: true, label: {en: Delivery site, fr: Site de livraison}}\n" +
		"      - {key: quote, kind: file, max_files: 3, min_files_if: [{when: {equals: {reason: change}}, min: 1}], label: {en: Quote}}\n"}

var (
	ctx      = context.Background()
	pdf      = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
	png      = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	exe      = []byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x03\x00>\x00")
	viewerOf = func(email string) desk.Viewer { return desk.Viewer{Principal: signedIn(email)} }
)

func upload(t *testing.T, e *desk.Engine, email, name string, content []byte) *desk.Attachment {
	t.Helper()
	a, err := e.Upload(ctx, signedIn(email), name, content)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func withFiles(s desk.Submission, ids ...string) desk.Submission {
	answers := map[string]any{}
	for k, v := range s.Answers {
		answers[k] = v
	}
	list := make([]any, len(ids))
	for i, id := range ids {
		list[i] = id
	}
	answers["quote"] = list
	s.Answers = answers
	return s
}

func countAttachments(t *testing.T, s *store.Store, where string) int {
	t.Helper()
	var n int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM desk_attachments WHERE `+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The size, the type and the name: what is kept is what the bytes are.
func TestUploadKeepsWhatTheBytesAre(t *testing.T) {
	e, s := newEngine(t, quoteField)
	// A PNG called x.pdf and a PDF called x.png: the name says nothing.
	if a := upload(t, e, alice, "x.pdf", png); a.MediaType != "image/png" || a.Size != len(png) || a.SHA256 != desk.SumBytes(png) {
		t.Errorf("%+v", a)
	}
	if a := upload(t, e, alice, "../x.png", pdf); a.MediaType != "application/pdf" || a.Name != "x.png" {
		t.Errorf("%+v", a)
	}
	before := countAttachments(t, s, "true")
	if _, err := e.Upload(ctx, signedIn(alice), "x.txt", exe); !errors.Is(err, desk.ErrAttachmentType) {
		t.Errorf("an executable called x.txt: %v", err)
	}
	if _, err := e.Upload(ctx, signedIn(alice), "x.txt", []byte("a\x00b")); !errors.Is(err, desk.ErrAttachmentType) {
		t.Errorf("text with a NUL: %v", err)
	}
	if _, err := e.Upload(ctx, signedIn(alice), "x.txt", nil); !errors.Is(err, desk.ErrAttachmentType) {
		t.Errorf("nothing: %v", err)
	}
	if _, err := e.Upload(ctx, signedIn(alice), "", pdf); err == nil {
		t.Error("no name")
	}
	if _, err := e.Upload(ctx, &auth.Principal{Subject: "token:ci", Kind: auth.KindToken, Email: alice}, "x.pdf", pdf); err == nil {
		t.Error("a token uploaded")
	}
	// Exactly 10 MiB is kept, a byte more is not.
	if a := upload(t, e, alice, "big.txt", bytes.Repeat([]byte("a"), desk.MaxAttachmentBytes)); a.Size != desk.MaxAttachmentBytes {
		t.Error(a.Size)
	}
	if _, err := e.Upload(ctx, signedIn(alice), "big.txt", bytes.Repeat([]byte("a"), desk.MaxAttachmentBytes+1)); !errors.Is(err, desk.ErrAttachmentTooLarge) {
		t.Errorf("10 MiB and a byte: %v", err)
	}
	if n := countAttachments(t, s, "true"); n != before+1 {
		t.Errorf("a refused upload stored something: %d then %d", before, n)
	}
}

func TestTheDailyQuotaIsPerPersonAndRolls(t *testing.T) {
	e, s := newEngine(t, quoteField)
	e.AttachmentQuota = int64(len(pdf)) * 2
	upload(t, e, alice, "a.pdf", pdf)
	upload(t, e, alice, "b.pdf", pdf)
	_, err := e.Upload(ctx, signedIn(alice), "c.pdf", pdf)
	var q *desk.QuotaError
	if !errors.Is(err, desk.ErrAttachmentQuota) || !errors.As(err, &q) || q.RetryAfter <= 0 {
		t.Fatalf("over the quota: %v", err)
	}
	upload(t, e, buyer1, "a.pdf", pdf) // somebody else is unaffected
	force(t, s, `UPDATE desk_attachments SET created_at = now() - interval '25 hours' WHERE created_by_email = $1`, alice)
	upload(t, e, alice, "c.pdf", pdf) // after a day the bytes no longer count
}

func TestATicketHoldsAtMost25MiB(t *testing.T) {
	e, s := newEngine(t, quoteField)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	big := bytes.Repeat([]byte("a"), desk.MaxAttachmentBytes)
	first := upload(t, e, alice, "a.txt", big)
	second := upload(t, e, alice, "b.txt", big)
	third := upload(t, e, alice, "c.txt", bytes.Repeat([]byte("a"), 4<<20))
	if _, err := e.AddAttachments(ctx, tk.ID, []string{first.ID, second.ID, third.ID}, viewerOf(alice)); err != nil {
		t.Fatal(err) // 24 MiB
	}
	more := upload(t, e, alice, "d.txt", bytes.Repeat([]byte("a"), 2<<20))
	before := written(t, s)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{more.ID}, viewerOf(alice)); !errors.Is(err, desk.ErrAttachmentTicketFull) {
		t.Fatalf("26 MiB: %v", err)
	}
	if after := written(t, s); after != before || countAttachments(t, s, "ticket_id IS NULL") != 1 {
		t.Error("a refusal attached something, or lost the pending upload")
	}
}

// Two references that together are too much cannot both succeed.
func TestTwoReferencesCannotExceedTheTicket(t *testing.T) {
	e, s := newEngine(t, quoteField)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	big := bytes.Repeat([]byte("a"), desk.MaxAttachmentBytes)
	var ids []string
	for range 3 {
		ids = append(ids, upload(t, e, alice, "a.txt", big).ID) // 30 MiB
	}
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, group := range [][]string{ids[:2], ids[2:]} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = e.AddAttachments(ctx, tk.ID, group, viewerOf(alice))
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		if err == nil {
			ok++
		} else if !errors.Is(err, desk.ErrAttachmentTicketFull) {
			t.Error(err)
		}
	}
	// 20 MiB then 10 MiB, in either order: the second one is over 25 MiB.
	if ok != 1 {
		t.Errorf("%d references succeeded: %v", ok, results)
	}
	if n := countAttachments(t, s, "ticket_id IS NOT NULL"); n != 1 && n != 2 {
		t.Errorf("%d attached", n)
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce(sum(size), 0) FROM desk_attachments WHERE ticket_id = $1`, tk.ID).Scan(&total); err != nil || total > desk.MaxTicketAttachmentBytes {
		t.Errorf("%d bytes attached: %v", total, err)
	}
}

func TestAnUploadIsReferencedOnceByItsOwner(t *testing.T) {
	e, _ := newEngine(t, quoteField)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	other := file(t, e, hardware("screen"), signedIn(buyer2))
	a := upload(t, e, alice, "a.pdf", pdf)
	// Somebody else, even on their own ticket, does not see it.
	if _, err := e.AddAttachments(ctx, other.ID, []string{a.ID}, viewerOf(buyer2)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another person: %v", err)
	}
	if _, err := e.AddAttachments(ctx, other.ID, []string{"00000000-0000-4000-8000-000000000000"}, viewerOf(buyer2)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such upload: %v", err)
	}
	// At filing too, and the same way.
	var bad *desk.InvalidForm
	if _, _, err := e.File(ctx, withFiles(hardware("screen"), a.ID), signedIn(buyer2)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("filing with another's upload: %v", err)
	}
	if _, err := e.AddAttachments(ctx, tk.ID, []string{a.ID}, viewerOf(alice)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddAttachments(ctx, tk.ID, []string{a.ID}, viewerOf(alice)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a second reference: %v", err)
	}
	if _, _, err := e.File(ctx, withFiles(hardware("screen"), a.ID), signedIn(alice)); !errors.As(err, &bad) {
		t.Errorf("filing with a used upload: %v", err)
	}
}

func TestWhoMayAddToATicket(t *testing.T) {
	e, _ := newEngine(t, quoteField)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	stranger := upload(t, e, "nobody@example.com", "a.pdf", pdf)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{stranger.ID}, viewerOf("nobody@example.com")); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("somebody who does not see the ticket: %v", err)
	}
	// An approver sees the ticket and may add to it.
	a := upload(t, e, admin1, "a.pdf", pdf)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{a.ID}, viewerOf(admin1)); err != nil {
		t.Error(err)
	}
	// A ticket that is over takes none.
	b := upload(t, e, alice, "b.pdf", pdf)
	for _, state := range []string{"resolved", "closed", "rejected", "cancelled"} {
		force(t, e.Store.DB, `UPDATE desk_tickets SET state = $2, hold_reason = NULL WHERE id = $1`, tk.ID, state)
		if _, err := e.AddAttachments(ctx, tk.ID, []string{b.ID}, viewerOf(alice)); !errors.Is(err, desk.ErrAttachmentClosed) {
			t.Errorf("%s: %v", state, err)
		}
	}
	if n := countAttachments(t, e.Store.DB, "id = '"+b.ID+"' AND ticket_id IS NULL"); n != 1 {
		t.Error("a refused reference did not leave the upload pending")
	}
}

func TestFilingChecksTheCounts(t *testing.T) {
	e, _ := newEngine(t, quoteField)
	change := hardware("screen")
	change.Answers["reason"] = "change"
	var bad *desk.InvalidForm
	// min_files_if holds for a change: one file at least.
	if _, err := e.Preview(ctx, change, signedIn(alice)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("preview of a change without a file: %v", err)
	}
	if _, _, err := e.File(ctx, change, signedIn(alice)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("a change without a file: %v", err)
	}
	a := upload(t, e, alice, "a.pdf", pdf)
	if tk := file(t, e, withFiles(change, a.ID), signedIn(alice)); tk.State == "" {
		t.Error("not filed")
	}
	// It does not hold for a replacement, which needs none.
	file(t, e, hardware("screen"), signedIn(alice))
	// More than max_files.
	var ids []string
	for range 4 {
		ids = append(ids, upload(t, e, alice, "a.pdf", pdf).ID)
	}
	if _, _, err := e.File(ctx, withFiles(hardware("screen"), ids...), signedIn(alice)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("four files: %v", err)
	}
	// What is not a list of identifiers.
	for _, answer := range []any{"x", []any{"x"}, []any{1}, []any{ids[0], ids[0]}} {
		s := hardware("screen")
		s.Answers["quote"] = answer
		if _, _, err := e.File(ctx, s, signedIn(alice)); !errors.As(err, &bad) {
			t.Errorf("%v: %v", answer, err)
		}
	}
}

func TestFilingIsIdempotentOverItsUploads(t *testing.T) {
	e, s := newEngine(t, quoteField)
	a := upload(t, e, alice, "a.pdf", pdf)
	sub := withFiles(hardware("screen"), a.ID)
	sub.IdempotencyKey = "k1"
	first, created, err := e.File(ctx, sub, signedIn(alice))
	if err != nil || !created {
		t.Fatal(created, err)
	}
	again, created, err := e.File(ctx, sub, signedIn(alice))
	if err != nil || created || again.ID != first.ID {
		t.Fatalf("the retry: %v %v %v", again, created, err)
	}
	b := upload(t, e, alice, "b.pdf", pdf)
	other := withFiles(hardware("screen"), b.ID)
	other.IdempotencyKey = "k1"
	if _, _, err := e.File(ctx, other, signedIn(alice)); !errors.Is(err, desk.ErrIdempotencyReuse) {
		t.Errorf("the same key with other uploads: %v", err)
	}
	if n := countAttachments(t, s, "ticket_id IS NOT NULL"); n != 1 {
		t.Errorf("%d attached", n)
	}
}

func approvalDigest(t *testing.T, s *store.Store, ticket string) string {
	t.Helper()
	var d string
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce(form_digest, '') FROM desk_approvals WHERE ticket_id = $1 AND decided_at IS NOT NULL`, ticket).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestADecisionKeepsTheDigestOfWhatItApproved(t *testing.T) {
	e, s := newEngine(t, quoteField)
	// Without an attachment it is what it always was.
	plain := file(t, e, hardware("screen"), signedIn(alice))
	approve(t, e, plain.ID, "purchasing-under-500", buyer1)
	if got := approvalDigest(t, s, plain.ID); got != plain.FormDigest {
		t.Errorf("without attachment: %q, want %q", got, plain.FormDigest)
	}
	// With one, the digest covers its content: the same form with other bytes decides otherwise.
	digests := map[string]bool{}
	for _, content := range [][]byte{pdf, append(bytes.Clone(pdf), '\n')} {
		a := upload(t, e, alice, "a.pdf", content)
		tk := file(t, e, withFiles(hardware("screen"), a.ID), signedIn(alice))
		approve(t, e, tk.ID, "purchasing-under-500", buyer1)
		got := approvalDigest(t, s, tk.ID)
		want := desk.DecisionDigest(tk.FormDigest, []desk.AttachmentRef{{Field: "quote", SHA256: desk.SumBytes(content)}})
		if got != want || got == tk.FormDigest {
			t.Errorf("with an attachment: %q, want %q", got, want)
		}
		digests[got] = true
	}
	if len(digests) != 2 {
		t.Error("two contents, one digest")
	}
}

func TestADecisionRefusesWhatChangedSinceItWasRead(t *testing.T) {
	e, s := newEngine(t, quoteField)
	tk := file(t, e, hardware("screen"), signedIn(alice))
	read, err := e.View(ctx, tk.ID, viewerOf(admin1))
	if err != nil || read.ApprovalDigest != tk.FormDigest {
		t.Fatal(read, err)
	}
	a := upload(t, e, alice, "a.pdf", pdf)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{a.ID}, viewerOf(alice)); err != nil {
		t.Fatal(err)
	}
	l := line(t, e, tk.ID, "purchasing-under-500")
	before := written(t, s)
	if _, err := e.DecideRead(ctx, tk.ID, l.ID, desk.Approve, "", read.ApprovalDigest, signedIn(admin1)); !errors.Is(err, desk.ErrDecisionChanged) {
		t.Fatalf("a decision on a stale digest: %v", err)
	}
	if after := written(t, s); after != before {
		t.Error("a refused decision wrote")
	}
	fresh, err := e.View(ctx, tk.ID, viewerOf(admin1))
	if err != nil || fresh.ApprovalDigest == read.ApprovalDigest || len(fresh.Attachments) != 1 {
		t.Fatal(fresh, err)
	}
	if _, err := e.DecideRead(ctx, tk.ID, l.ID, desk.Approve, "", fresh.ApprovalDigest, signedIn(admin1)); err != nil {
		t.Fatal(err)
	}
	if got := approvalDigest(t, s, tk.ID); got != fresh.ApprovalDigest {
		t.Errorf("kept %q, read %q", got, fresh.ApprovalDigest)
	}
}

// The delay that rejects keeps the same digest as a person's decision would.
func TestATimeoutKeepsTheSameDigest(t *testing.T) {
	e, s := newEngine(t, quoteField, delayed(", on_timeout: reject"))
	a := upload(t, e, alice, "a.pdf", pdf)
	tk := file(t, e, withFiles(hardware("screen"), a.ID), signedIn(alice))
	want := desk.DecisionDigest(tk.FormDigest, []desk.AttachmentRef{{Field: "quote", SHA256: desk.SumBytes(pdf)}})
	age(t, s, 5)
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := approvalDigest(t, s, tk.ID); got != want {
		t.Errorf("timeout kept %q, want %q", got, want)
	}
}

func TestDownloadIsForWhoSeesTheTicket(t *testing.T) {
	e, _ := newEngine(t, quoteField)
	a := upload(t, e, alice, "q.pdf", pdf)
	tk := file(t, e, withFiles(hardware("screen"), a.ID), signedIn(alice))
	for _, who := range []string{alice, admin1, buyer1} { // requester, approver, and a member of the approving group
		got, content, err := e.Download(ctx, tk.ID, a.ID, viewerOf(who))
		if err != nil || !bytes.Equal(content, pdf) || got.Name != "q.pdf" || got.Field != "quote" {
			t.Errorf("%s: %v %v", who, got, err)
		}
	}
	admin := desk.Viewer{Principal: signedIn("desk.admin@example.com"), DeskAdmin: true}
	if _, _, err := e.Download(ctx, tk.ID, a.ID, admin); err != nil {
		t.Errorf("a desk administrator: %v", err)
	}
	var messages []string
	for _, c := range []struct{ ticket, attachment, who string }{
		{tk.ID, a.ID, "nobody@example.com"},
		{"00000000-0000-4000-8000-000000000000", a.ID, alice},
		{tk.ID, "00000000-0000-4000-8000-000000000000", alice},
		{tk.ID, "not-an-id", alice},
	} {
		_, _, err := e.Download(ctx, c.ticket, c.attachment, viewerOf(c.who))
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%+v: %v", c, err)
		} else {
			messages = append(messages, err.Error())
		}
	}
	if len(messages) == 4 && (messages[0] != messages[1] || messages[1] != messages[2]) {
		t.Errorf("the refusals differ: %q", messages)
	}
	// An attachment of another ticket is not this ticket's.
	other := file(t, e, hardware("screen"), signedIn(alice))
	if _, _, err := e.Download(ctx, other.ID, a.ID, viewerOf(alice)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("another ticket: %v", err)
	}
}

// Only a pending upload older than a day goes, and only it.
func TestTickPurgesOldPendingUploadsOnly(t *testing.T) {
	var logs bytes.Buffer
	e, s := newEngine(t, quoteField)
	e.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	tk := file(t, e, hardware("screen"), signedIn(alice))
	old := upload(t, e, alice, "CANARY-name-old.pdf", pdf)
	fresh := upload(t, e, alice, "fresh.pdf", pdf)
	attached := upload(t, e, alice, "attached.pdf", pdf)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{attached.ID}, viewerOf(alice)); err != nil {
		t.Fatal(err)
	}
	force(t, s, `UPDATE desk_attachments SET created_at = now() - interval '25 hours' WHERE id = $1 OR id = $2`, old.ID, attached.ID)
	force(t, s, `UPDATE desk_attachments SET created_at = now() - interval '23 hours' WHERE id = $1`, fresh.ID)
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if n := countAttachments(t, s, "id = '"+old.ID+"'"); n != 0 {
		t.Error("the old pending upload stayed")
	}
	if n := countAttachments(t, s, "id IN ('"+fresh.ID+"', '"+attached.ID+"')"); n != 2 {
		t.Error("the purge took more than the old pending upload")
	}
	out := logs.String()
	if !strings.Contains(out, "attachment.purged") || !strings.Contains(out, old.ID) || strings.Contains(out, "CANARY") {
		t.Errorf("the log of the purge: %s", out)
	}
	// Nothing attached is ever deleted, whoever asks.
	if _, err := s.Pool.Exec(ctx, `DELETE FROM desk_attachments WHERE id = $1`, attached.ID); err == nil {
		t.Error("an attached file was deleted")
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE desk_attachments SET content = 'x'::bytea, size = 1 WHERE id = $1`, attached.ID); err == nil {
		t.Error("an attached file was changed")
	}
}

// What somebody wrote in a file, its name or its content, is in no event, outbox row or log.
func TestNothingOfAnAttachmentIsWrittenElsewhere(t *testing.T) {
	var logs bytes.Buffer
	e, s := newEngine(t, quoteField)
	e.Log = slog.New(slog.NewJSONHandler(&logs, nil))
	content := []byte("CANARY-content distinctive text of a quote")
	a := upload(t, e, alice, "CANARY-name.txt", content)
	tk := file(t, e, withFiles(hardware("screen"), a.ID), signedIn(alice))
	b := upload(t, e, alice, "CANARY-second.txt", content)
	if _, err := e.AddAttachments(ctx, tk.ID, []string{b.ID}, viewerOf(alice)); err != nil {
		t.Fatal(err)
	}
	approve(t, e, tk.ID, "purchasing-under-500", buyer1)
	if _, _, err := e.Download(ctx, tk.ID, a.ID, viewerOf(alice)); err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var dump string
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce((SELECT string_agg(data::text, ' ') FROM desk_events), '') || ' ' ||
		coalesce((SELECT string_agg(o::text, ' ') FROM desk_outbox o), '') || ' ' ||
		coalesce((SELECT string_agg(t.title || ' ' || t.form::text, ' ') FROM desk_tickets t), '')`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump+logs.String(), "CANARY") {
		t.Errorf("a file's text got out: %s", dump)
	}
	var events []map[string]any
	rows, err := s.Pool.Query(ctx, `SELECT data FROM desk_events WHERE kind = 'attachment.added' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var raw []byte
		var m map[string]any
		if err := rows.Scan(&raw); err != nil || json.Unmarshal(raw, &m) != nil {
			t.Fatal(err)
		}
		events = append(events, m)
	}
	if len(events) != 2 || events[0]["sha256"] != "sha256:"+desk.SumBytes(content) || events[0]["size"] == nil {
		t.Errorf("events: %v", events)
	}
}

// An assistant files without bytes: a file field it gives is refused, and one it leaves
// empty fails the count of the definition.
func TestMCPCannotFillAFileField(t *testing.T) {
	e, _ := newEngine(t, quoteField)
	a := upload(t, e, alice, "a.pdf", pdf)
	var bad *desk.InvalidForm
	viaMCP := withFiles(hardware("screen"), a.ID)
	viaMCP.Via = desk.ViaMCP
	if _, _, err := e.File(ctx, viaMCP, signedIn(alice)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("files given through MCP: %v", err)
	}
	change := hardware("screen")
	change.Answers["reason"] = "change"
	change.Via = desk.ViaMCP
	if _, _, err := e.File(ctx, change, signedIn(alice)); !errors.As(err, &bad) || bad.Errors[0].Field != "quote" {
		t.Errorf("a change without a file through MCP: %v", err)
	}
	if n := countAttachments(t, e.Store.DB, "ticket_id IS NULL"); n != 1 {
		t.Errorf("the upload was used: %d pending", n)
	}
}
