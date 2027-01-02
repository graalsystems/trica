package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
)

// A file field on the hardware type: up to two files, one at least for a change.
var quoteEdit = [3]string{"types.yaml",
	"      - {key: delivery_site, kind: text, share_with_provider: true, label: {en: Delivery site, fr: Site de livraison}}\n",
	"      - {key: delivery_site, kind: text, share_with_provider: true, label: {en: Delivery site, fr: Site de livraison}}\n" +
		"      - {key: quote, kind: file, max_files: 2, min_files_if: [{when: {equals: {reason: change}}, min: 1}], label: {en: Quote}}\n"}

var (
	testPDF = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
	testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	testEXE = []byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x03\x00>\x00")
)

// upload sends the bytes themselves and returns the attachment, or the answer.
func (e *deskEnv) upload(token, name string, content []byte, status int) api.DeskAttachment {
	e.t.Helper()
	r := e.do("POST", "/api/v1/desk/attachments?name="+url.QueryEscape(name), token, content)
	if r.Status != status {
		e.t.Fatalf("upload: %d, want %d: %s", r.Status, status, r.Body)
	}
	e.validate("POST", "/api/v1/desk/attachments?name="+url.QueryEscape(name), token, "", r)
	var out api.DeskAttachment
	if status == 201 {
		r.json(e.t, &out)
	}
	return out
}

func (e *deskEnv) fileWith(token, answers string) api.DeskTicket {
	e.t.Helper()
	var out api.DeskTicket
	e.call("POST", "/tickets", token, `{"type":"standard-hardware","answers":{"item":"screen","reason":"replacement","entity":"fr",`+answers+`}}`, 201, &out)
	return out
}

func TestDeskUploadDecidesTheTypeFromTheContent(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	some := e.person("some.one")
	// A PNG called x.pdf is a PNG, a PDF called x.png a PDF.
	if a := e.upload(some, "x.pdf", testPNG, 201); a.MediaType != "image/png" || a.Size != len(testPNG) || a.AttachedAt != nil {
		t.Errorf("%+v", a)
	}
	if a := e.upload(some, "x.png", testPDF, 201); a.MediaType != "application/pdf" {
		t.Errorf("%+v", a)
	}
	// An executable called x.txt, text with a NUL, and nothing, are refused as such.
	for name, body := range map[string][]byte{"x.txt": testEXE, "y.txt": []byte("a\x00b"), "z.txt": nil} {
		r := e.do("POST", "/api/v1/desk/attachments?name="+name, some, body)
		wantProblem(t, r, 415, "attachment-type")
	}
	wantProblem(t, e.do("POST", "/api/v1/desk/attachments", some, testPDF), 422, "invalid-form")
	// 10 MiB is kept, a byte more is refused with its own problem, a body far over is cut.
	e.upload(some, "big.txt", bytes.Repeat([]byte("a"), 10<<20), 201)
	wantProblem(t, e.do("POST", "/api/v1/desk/attachments?name=big.txt", some, bytes.Repeat([]byte("a"), 10<<20+1)), 413, "attachment-too-large")
	wantProblem(t, e.do("POST", "/api/v1/desk/attachments?name=big.txt", some, bytes.Repeat([]byte("a"), api.MaxDeskUpload+1)), 413, "too-large")
	// Somebody without desk.use, and a token that is no person.
	wantProblem(t, e.do("POST", "/api/v1/desk/attachments?name=a.pdf", "", testPDF), 401, "unauthenticated")
}

func TestDeskUploadQuota(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	e.engine.AttachmentQuota = int64(len(testPDF)) * 2
	some, other := e.person("some.one"), e.person("other.one")
	e.upload(some, "a.pdf", testPDF, 201)
	e.upload(some, "b.pdf", testPDF, 201)
	r := e.do("POST", "/api/v1/desk/attachments?name=c.pdf", some, testPDF)
	wantProblem(t, r, 429, "attachment-quota")
	if r.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	e.upload(other, "a.pdf", testPDF, 201)
}

func TestDeskDownloadIsForWhoSeesTheTicketAndNeverInline(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	some, approver, stranger := e.person("some.one"), e.person("admin.one"), e.person("nobody")
	a := e.upload(some, "a\"b;c=d\r\nX-Evil: 1.pdf", testPDF, 201)
	tk := e.fileWith(some, `"quote":["`+a.ID+`"]`)
	if len(tk.Attachments) != 1 || tk.Attachments[0].ID != a.ID || tk.Attachments[0].Field != "quote" || tk.Attachments[0].AddedAfterApproval {
		t.Fatalf("%+v", tk.Attachments)
	}
	path := "/api/v1/desk/tickets/" + tk.ID + "/attachments/" + a.ID
	for name, token := range map[string]string{"requester": some, "approver": approver} {
		r := e.get(path, token)
		if r.Status != 200 {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
		e.validate("GET", path, token, "", r)
		cd := r.Header.Get("Content-Disposition")
		if !strings.HasPrefix(cd, "attachment;") || strings.ContainsAny(cd, "\r\n") {
			t.Errorf("%s: Content-Disposition %q", name, cd)
		}
		if len(r.Header.Values("X-Evil")) != 0 {
			t.Errorf("%s: the name started a header", name)
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("Content-Type") != "application/pdf" {
			t.Errorf("%s: headers %v", name, r.Header)
		}
		sum := sha256.Sum256(r.Body)
		if !bytes.Equal(r.Body, testPDF) || hex.EncodeToString(sum[:]) != a.SHA256 {
			t.Errorf("%s: the bytes are not the ones uploaded", name)
		}
	}
	// A stranger, an unknown ticket and an unknown attachment are told the same thing.
	none := "00000000-0000-4000-8000-000000000000"
	var bodies []api.Problem
	for _, p := range []string{path, "/api/v1/desk/tickets/" + none + "/attachments/" + a.ID, "/api/v1/desk/tickets/" + tk.ID + "/attachments/" + none} {
		token := stranger
		if strings.HasSuffix(p, none) {
			token = some
		}
		bodies = append(bodies, wantProblem(t, e.get(p, token), 404, "not-found"))
	}
	for _, p := range bodies[1:] {
		if p.Title != bodies[0].Title || p.Detail != bodies[0].Detail || p.Type != bodies[0].Type {
			t.Errorf("the refusals differ: %+v %+v", bodies[0], p)
		}
	}
	// Nor may the stranger attach to it, with the same answer.
	mine := e.upload(stranger, "a.pdf", testPDF, 201)
	r := e.do("POST", "/api/v1/desk/tickets/"+tk.ID+"/attachments", stranger, `{"uploads":["`+mine.ID+`"]}`)
	wantProblem(t, r, 404, "not-found")
}

func TestDeskFilingChecksTheFileCounts(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	some := e.person("some.one")
	change := `{"type":"standard-hardware","answers":{"item":"screen","reason":"change","entity":"fr"}}`
	p := wantProblem(t, e.do("POST", "/api/v1/desk/tickets", some, change), 422, "invalid-form")
	if len(p.Errors) != 1 || p.Errors[0].Field != "quote" {
		t.Errorf("%+v", p.Errors)
	}
	wantProblem(t, e.do("POST", "/api/v1/desk/tickets/preview", some, change), 422, "invalid-form")
	a := e.upload(some, "a.pdf", testPDF, 201)
	e.call("POST", "/tickets", some, strings.Replace(change, `"entity":"fr"`, `"entity":"fr","quote":["`+a.ID+`"]`, 1), 201, nil)
	// A replacement needs none.
	e.fileWith(some, `"old_device":"none"`)
	// Three files when two are the most.
	var ids []string
	for range 3 {
		ids = append(ids, `"`+e.upload(some, "a.pdf", testPDF, 201).ID+`"`)
	}
	wantProblem(t, e.do("POST", "/api/v1/desk/tickets", some,
		`{"type":"standard-hardware","answers":{"item":"screen","reason":"replacement","entity":"fr","quote":[`+strings.Join(ids, ",")+`]}}`), 422, "invalid-form")
	// The form says how many files a field takes.
	var typ api.DeskType
	e.call("GET", "/types/standard-hardware", some, "", 200, &typ)
	for _, f := range typ.Fields {
		if f.Key == "quote" && (f.Kind != "file" || f.MaxFiles != 2) {
			t.Errorf("%+v", f)
		}
	}
}

// An approver reads a digest, decides on it, and a file added meanwhile is refused; a file
// added after the first decision is marked.
func TestDeskDecisionSeesWhatItApproves(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	some, approver := e.person("some.one"), e.person("admin.one")
	first := e.upload(some, "first.pdf", testPDF, 201)
	tk := e.fileWith(some, `"quote":["`+first.ID+`"]`)
	read := tk.ApprovalDigest
	if read == "" {
		t.Fatal("no digest")
	}
	second := e.upload(some, "second.pdf", testPNG, 201)
	var added api.DeskTicket
	e.call("POST", "/tickets/"+tk.ID+"/attachments", some, `{"uploads":["`+second.ID+`"]}`, 201, &added)
	if added.ApprovalDigest == read || len(added.Attachments) != 2 || added.Version <= tk.Version {
		t.Fatalf("digest %q then %q, %d attachments, version %d then %d", read, added.ApprovalDigest, len(added.Attachments), tk.Version, added.Version)
	}
	for _, f := range added.Attachments {
		if f.AddedAfterApproval {
			t.Errorf("%s is marked before any decision", f.Name)
		}
	}
	line := added.Approvals[0].ID
	decision := func(digest string) string {
		return `{"verdict":"approve","digest":"` + digest + `"}`
	}
	wantProblem(t, e.do("POST", "/api/v1/desk/tickets/"+tk.ID+"/approvals/"+line+"/decision", approver, decision(read)), 409, "decision-changed")
	var decided api.DeskTicket
	e.call("POST", "/tickets/"+tk.ID+"/approvals/"+line+"/decision", approver, decision(added.ApprovalDigest), 200, &decided)
	// After the decision, a file is marked; the others are not.
	third := e.upload(some, "third.pdf", testPDF, 201)
	var after api.DeskTicket
	e.call("POST", "/tickets/"+tk.ID+"/attachments", some, `{"uploads":["`+third.ID+`"]}`, 201, &after)
	marks := map[string]bool{}
	for _, f := range after.Attachments {
		marks[f.Name] = f.AddedAfterApproval
	}
	if len(marks) != 3 || marks["first.pdf"] || marks["second.pdf"] || !marks["third.pdf"] {
		t.Errorf("marks: %v", marks)
	}
}

// Uploads, attachments and downloads are in the audit log by identifier, size and digest.
func TestDeskAttachmentsLeaveNoTextInTheAuditLog(t *testing.T) {
	e := newDeskEnv(t, quoteEdit)
	some := e.person("some.one")
	content := []byte("CANARY-content of a quote")
	a := e.upload(some, "CANARY-name.txt", content, 201)
	tk := e.fileWith(some, `"quote":["`+a.ID+`"]`)
	b := e.upload(some, "CANARY-second.txt", content, 201)
	e.call("POST", "/tickets/"+tk.ID+"/attachments", some, `{"uploads":["`+b.ID+`"]}`, 201, nil)
	e.get("/api/v1/desk/tickets/"+tk.ID+"/attachments/"+a.ID, some)
	var dump string
	if err := e.st.Pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(a::text, ' '), '') FROM audit_log a`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dump, "CANARY") || !strings.Contains(dump, "desk.attachment.upload") || !strings.Contains(dump, b.ID) {
		t.Errorf("audit log: %s", dump)
	}
}
