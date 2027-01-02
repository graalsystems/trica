package desk_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
	"github.com/graalsystems/trica/internal/testdb"
)

// The people of the example definitions.
const (
	alice    = "some.one@example.com" // in no group
	admin1   = "admin.one@example.com"
	admin2   = "admin.two@example.com"
	buyer1   = "buyer.one@example.com"
	buyer2   = "buyer.two@example.com"
	techLead = "tech.lead@example.com"
	ops1     = "ops.one@example.com"
)

// signedIn is a person at a keyboard.
func signedIn(email string) *auth.Principal {
	return &auth.Principal{Subject: "user:" + email, Kind: auth.KindUser, Email: email, Name: "N " + email, Interactive: true}
}

// newEngine returns an engine on the example definitions, edited.
func newEngine(t *testing.T, edits ...[3]string) (*desk.Engine, *store.Store) {
	t.Helper()
	s := testdb.New(t)
	if _, err := newLoader(s, definitions(t, edits...)).Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	return &desk.Engine{Store: &desk.Store{DB: s}}, s
}

// unchecked puts definitions in force without the validator, which refuses the ones the
// engine must still hold its ground against.
func unchecked(t *testing.T, s *store.Store, revision int, edits ...[3]string) {
	t.Helper()
	dir := definitions(t, edits...)
	files := map[string]string{}
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(raw)
	}
	content, err := json.Marshal(map[string]any{"files": files})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(context.Background(), `INSERT INTO desk_definitions (revision, digest, content)
		VALUES ($1::bigint, 'sha256:' || repeat('b', 64), $2)`, revision, content); err != nil {
		t.Fatal(err)
	}
}

func hardware(item string) desk.Submission {
	return desk.Submission{Type: "standard-hardware", Via: desk.ViaPortal,
		Answers: map[string]any{"item": item, "reason": "replacement", "entity": "fr"}}
}

func licence(product string) desk.Submission {
	return desk.Submission{Type: "software-licence", Via: desk.ViaPortal,
		Answers: map[string]any{"product": product, "entity": "fr"}}
}

func incident() desk.Submission {
	return desk.Submission{Type: "equipment-incident", Via: desk.ViaPortal,
		Answers: map[string]any{"equipment": "screen", "symptom": "black"}}
}

func file(t *testing.T, e *desk.Engine, s desk.Submission, p *auth.Principal) *desk.Ticket {
	t.Helper()
	got, created, err := e.File(context.Background(), s, p)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	return got
}

// plan words the lines of a ticket: stage group state holder.
func plan(t *testing.T, e *desk.Engine, ticket string) []string {
	t.Helper()
	lines, err := e.Store.Approvals(context.Background(), ticket)
	if err != nil {
		t.Fatal(err)
	}
	return words(lines)
}

func words(lines []desk.ApprovalLine) []string {
	var out []string
	for _, l := range lines {
		holder := l.Holder
		if l.Blocked {
			holder = "BLOCKED"
		}
		out = append(out, strings.TrimSpace(strings.Join([]string{string(rune('0' + l.Stage)), l.Group, l.State, holder}, " ")))
	}
	return out
}

func written(t *testing.T, s *store.Store) string {
	t.Helper()
	var out string
	if err := s.Pool.QueryRow(context.Background(), `SELECT concat_ws(' ',
		(SELECT count(*) FROM desk_tickets), (SELECT count(*) FROM desk_approvals), (SELECT count(*) FROM desk_events),
		(SELECT count(*) FROM desk_outbox), (SELECT count(*) FROM audit_log),
		(SELECT last_value FROM desk_ticket_key_seq), (SELECT is_called FROM desk_ticket_key_seq))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func storedForm(t *testing.T, s *store.Store, ticket string) map[string]any {
	t.Helper()
	var raw string
	if err := s.Pool.QueryRow(context.Background(), `SELECT form::text FROM desk_tickets WHERE id = $1`, ticket).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFilingDrawsTheApprovalPlan(t *testing.T) {
	e, s := newEngine(t)
	for _, c := range []struct {
		name   string
		submit desk.Submission
		who    string
		amount int64
		title  string
		lines  []string
	}{
		{"above the threshold", hardware("laptop-a-dev"), alice, 210000, "Standard hardware: Laptop A, developer profile",
			[]string{"1 purchasing requested purchasing"}},
		{"below the threshold", hardware("screen"), alice, 30000, "Standard hardware: Screen",
			[]string{"1 purchasing-under-500 requested purchasing-under-500"}},
		{"a tag adds a second stage", licence("assistant-premium"), alice, 120000, "Software licence: Assistant premium seat",
			[]string{"1 purchasing requested purchasing", "2 technical-direction pending"}},
		{"a typed amount, two lines side by side", desk.Submission{Type: "other-purchase", Via: desk.ViaAPI,
			Answers: map[string]any{"what": "a camera", "estimate": float64(49999)}}, alice, 49999, "Other purchase",
			[]string{"1 purchasing-under-500 requested purchasing-under-500", "1 technical-direction requested technical-direction"}},
		{"the requester leaves no approver but one", hardware("screen"), admin1, 30000, "Standard hardware: Screen",
			[]string{"1 purchasing-under-500 requested purchasing-under-500"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			preview, err := e.Preview(context.Background(), c.submit, signedIn(c.who))
			if err != nil {
				t.Fatal(err)
			}
			got := file(t, e, c.submit, signedIn(c.who))
			if got.State != "awaiting_approval" || got.RequesterEmail != c.who || got.FiledByEmail != c.who ||
				got.AmountCents == nil || *got.AmountCents != c.amount || got.Currency != "EUR" || got.Title != c.title ||
				got.DefinitionRevision != 1 || !strings.HasPrefix(got.TypeDigest, "sha256:") || got.Version != 1 {
				t.Errorf("ticket: %+v", got)
			}
			if p := plan(t, e, got.ID); !slices.Equal(p, c.lines) {
				t.Errorf("lines: %q, want %q", p, c.lines)
			}
			// The fingerprint is that of the form as the database holds it.
			digest, err := desk.FormDigest(storedForm(t, s, got.ID))
			if err != nil || digest != got.FormDigest || preview.FormDigest != digest {
				t.Errorf("form digest %q, preview %q, stored form %q (%v)", got.FormDigest, preview.FormDigest, digest, err)
			}
			if preview.State != got.State || preview.TypeDigest != got.TypeDigest || *preview.AmountCents != c.amount ||
				len(preview.Approvals) != len(c.lines) || preview.Approvals[0].Holder == "" {
				t.Errorf("preview: %+v", preview)
			}
		})
	}
}

func TestPreviewWritesNothing(t *testing.T) {
	e, s := newEngine(t)
	before := written(t, s)
	sub := hardware("screen")
	sub.IdempotencyKey = "k"
	for range 2 {
		if _, err := e.Preview(context.Background(), sub, signedIn(alice)); err != nil {
			t.Fatal(err)
		}
	}
	if after := written(t, s); after != before {
		t.Errorf("a preview wrote: %q then %q", before, after)
	}
}

// Only the lines below the threshold are left: an expensive item has no approval route,
// and neither does an item that lost its price. Neither is ever opened.
func TestNoApprovalRoute(t *testing.T) {
	gone := [3]string{"types.yaml", "      - {stage: 1, group: purchasing, when: {gte: {amount: 50000}}, fallback: [direction]}\n    tasks:\n      - {key: record-purchase, kind: internal, group: office-admin}\n      - {key: provider-order", "    tasks:\n      - {key: record-purchase, kind: internal, group: office-admin}\n      - {key: provider-order"}
	for name, edits := range map[string][][3]string{
		"no line for the amount": {gone},
		"no price, so no amount": {{"catalogs.yaml", "price_cents: 30000, currency: EUR", "tags: []"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := testdb.New(t)
			item := "screen"
			if name == "no line for the amount" {
				item = "laptop-a"
			}
			unchecked(t, s, 1, edits...)
			e := &desk.Engine{Store: &desk.Store{DB: s}}
			before := written(t, s)
			if _, err := e.Preview(context.Background(), hardware(item), signedIn(alice)); !errors.Is(err, desk.ErrNoApprovalRoute) {
				t.Errorf("preview: %v", err)
			}
			if _, _, err := e.File(context.Background(), hardware(item), signedIn(alice)); !errors.Is(err, desk.ErrNoApprovalRoute) {
				t.Errorf("filing: %v", err)
			}
			if after := written(t, s); after != before {
				t.Errorf("a refused filing wrote: %q then %q", before, after)
			}
		})
	}
}

func TestWhoMayFile(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	colleague := &desk.Beneficiary{Email: "New.Person@example.com", Name: "New Person"}
	future := &desk.Beneficiary{Name: "Next Month", ArrivalDate: "2030-02-01", Entity: "fr"}
	for_ := func(b *desk.Beneficiary) desk.Submission {
		sub := hardware("screen")
		sub.For = b
		return sub
	}
	token := signedIn(admin1)
	token.Kind, token.Subject = auth.KindToken, "token:1"
	anonymous := signedIn("")
	exchanged := signedIn(admin1)
	exchanged.Interactive, exchanged.Delegated = false, true

	before := written(t, s)
	for name, c := range map[string]struct {
		submit desk.Submission
		who    *auth.Principal
		want   error
	}{
		"an API token":                         {for_(nil), token, desk.ErrHumanOnly},
		"nobody":                               {for_(nil), nil, desk.ErrHumanOnly},
		"no verified address":                  {for_(nil), anonymous, desk.ErrIdentityIncomplete},
		"not in filing.on_behalf":              {for_(colleague), signedIn(alice), desk.ErrNotAllowed},
		"a future colleague, not on_behalf":    {for_(future), signedIn(alice), desk.ErrNotAllowed},
		"an exchanged token for somebody else": {for_(colleague), exchanged, desk.ErrNotAllowed},
		"an unknown type":                      {desk.Submission{Type: "nothing", Via: desk.ViaPortal}, signedIn(alice), desk.ErrUnknownType},
	} {
		if _, err := e.Preview(ctx, c.submit, c.who); !errors.Is(err, c.want) {
			t.Errorf("%s: preview: %v, want %v", name, err, c.want)
		}
		if _, _, err := e.File(ctx, c.submit, c.who); !errors.Is(err, c.want) {
			t.Errorf("%s: filing: %v, want %v", name, err, c.want)
		}
	}
	if after := written(t, s); after != before {
		t.Fatalf("a refused filing wrote: %q then %q", before, after)
	}

	t.Run("an exchanged token files for its person", func(t *testing.T) {
		file(t, e, for_(nil), exchanged)
	})
	t.Run("naming oneself is not filing for somebody else", func(t *testing.T) {
		got := file(t, e, for_(&desk.Beneficiary{Email: "Some.One@example.com"}), signedIn(alice))
		if got.RequesterEmail != alice || got.RequesterSub != "user:"+alice || got.RequesterName != "N "+alice {
			t.Errorf("%+v", got)
		}
	})
	t.Run("a colleague becomes the requester", func(t *testing.T) {
		got := file(t, e, for_(colleague), signedIn(admin1))
		if got.RequesterEmail != "new.person@example.com" || got.RequesterName != "New Person" || got.RequesterSub != "" ||
			got.FiledByEmail != admin1 || got.FiledByActor != "user:"+admin1 {
			t.Errorf("%+v", got)
		}
		// The filer is in the group of the line and does not count; its other member does.
		if p := plan(t, e, got.ID); !slices.Equal(p, []string{"1 purchasing-under-500 requested purchasing-under-500"}) {
			t.Error(p)
		}
	})
	t.Run("a future colleague has a name, a date and an entity, and no address", func(t *testing.T) {
		got := file(t, e, for_(future), signedIn(admin1))
		if got.RequesterEmail != "" || got.RequesterSub != "" || got.RequesterName != "Next Month" ||
			got.ArrivalDate != "2030-02-01" || got.ArrivalEntity != "fr" || got.FiledByEmail != admin1 {
			t.Errorf("%+v", got)
		}
	})
}

func TestFilingByGroupOnly(t *testing.T) {
	e, _ := newEngine(t, [3]string{"types.yaml", "filing: {by: [everyone], on_behalf: [office-admin]}",
		"filing: {by: [licence-admins], on_behalf: [office-admin]}"})
	if _, _, err := e.File(context.Background(), hardware("screen"), signedIn(alice)); !errors.Is(err, desk.ErrNotAllowed) {
		t.Errorf("outside the group: %v", err)
	}
	file(t, e, hardware("screen"), signedIn(ops1))
}

func TestBeneficiaryIsChecked(t *testing.T) {
	e, _ := newEngine(t)
	for name, c := range map[string]struct {
		b     desk.Beneficiary
		field string
	}{
		"not an address":                    {desk.Beneficiary{Email: "somebody"}, "for.email"},
		"an address and an arrival":         {desk.Beneficiary{Email: alice, ArrivalDate: "2030-01-01"}, "for"},
		"a future colleague without a name": {desk.Beneficiary{ArrivalDate: "2030-01-01", Entity: "fr"}, "for.name"},
		"a future colleague without a date": {desk.Beneficiary{Name: "N", Entity: "fr"}, "for.arrival_date"},
		"a future colleague without entity": {desk.Beneficiary{Name: "N", ArrivalDate: "2030-01-01"}, "for.entity"},
		"a name with a control character":   {desk.Beneficiary{Email: alice, Name: "a\x00b"}, "for.name"},
	} {
		sub := hardware("screen")
		sub.For = &c.b
		_, _, err := e.File(context.Background(), sub, signedIn(admin1))
		var bad *desk.InvalidForm
		if !errors.As(err, &bad) || len(bad.Errors) != 1 || bad.Errors[0].Field != c.field {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// kinds adds to the examples a type with a field of every kind served.
var kinds = [3]string{"types.yaml", "types:\n", `types:
  - key: kinds
    kind: request
    title: {en: Kinds}
    filing: {by: [everyone]}
    fields:
      - {key: short, kind: text, max_length: 5, label: {en: a}}
      - {key: long, kind: long_text, label: {en: a}}
      - {key: one, kind: choice, options: [x, y], label: {en: a}}
      - {key: many, kind: multi_choice, options: [x, y, z], label: {en: a}}
      - {key: count, kind: number, label: {en: a}}
      - {key: sum, kind: amount, currency: EUR, label: {en: a}}
      - {key: day, kind: date, label: {en: a}}
      - {key: yes_no, kind: boolean, required: true, label: {en: a}}
`}

func TestAnswersAreCheckedAndCanonical(t *testing.T) {
	e, s := newEngine(t, kinds)
	ctx := context.Background()
	submit := func(answers map[string]any) desk.Submission {
		return desk.Submission{Type: "kinds", Via: desk.ViaPortal, Answers: answers}
	}
	for field, bad := range map[string][]any{
		"short":   {"sixsix", "a\nb", 3, "a\x00"},
		"long":    {strings.Repeat("é", 4001), "a\x07", "\xff"},
		"one":     {"w", 1, []any{"x"}},
		"many":    {"x", []any{"x", "w"}, []any{1}},
		"count":   {"3", 1.5, true},
		"sum":     {-1, "3"},
		"day":     {"2030-02-30", "tomorrow", 1},
		"yes_no":  {"true", nil},
		"missing": {"anything"},
	} {
		for _, v := range bad {
			answers := map[string]any{"yes_no": true}
			answers[field] = v
			_, err := e.Preview(ctx, submit(answers), signedIn(alice))
			var got *desk.InvalidForm
			if !errors.As(err, &got) || len(got.Errors) != 1 || got.Errors[0].Field != field {
				t.Errorf("%s = %#v: %v", field, v, err)
			}
		}
	}

	got := file(t, e, submit(map[string]any{
		"short": "  ab  ", "long": "one\r\ntwo\t", "one": "", "many": []any{"z", "x", "z"}, "count": float64(-3),
		"sum": json.Number("120"), "day": "", "yes_no": false,
	}), signedIn(alice))
	raw, err := json.Marshal(storedForm(t, s, got.ID))
	const want = `{"count":-3,"long":"one\ntwo","many":["x","z"],"short":"ab","sum":120,"yes_no":false}`
	if err != nil || string(raw) != want {
		t.Errorf("stored form %s, want %s (%v)", raw, want, err)
	}
	if got.State != "open" || got.AmountCents != nil {
		t.Errorf("a type without approvals: %+v", got)
	}
}

func TestFilingTwice(t *testing.T) {
	e, s := newEngine(t)
	ctx := context.Background()
	sub := hardware("screen")
	sub.IdempotencyKey = "once"
	first := file(t, e, sub, signedIn(alice))
	before := written(t, s)

	// Newer definitions that no longer offer the item: the retry still gets its ticket.
	if _, err := newLoader(s, definitions(t, revision("2"), [3]string{"catalogs.yaml",
		`    - {key: screen, label: {en: Screen, fr: Écran}, price_cents: 30000, currency: EUR}` + "\n", ""})).Load(ctx, "system:test"); err != nil {
		t.Fatal(err)
	}
	after := written(t, s)
	got, created, err := e.File(ctx, sub, signedIn(alice))
	if err != nil || created || got.ID != first.ID {
		t.Fatal(got, created, err)
	}
	if written(t, s) != after {
		t.Error("a retry wrote")
	}
	// The same key with another answer, or for another person, is another request.
	other := sub
	other.Answers = map[string]any{"item": "laptop-a", "reason": "change", "entity": "fr"}
	forThem := sub
	forThem.For = &desk.Beneficiary{Email: "other@example.com"}
	for name, c := range map[string]desk.Submission{"other answers": other, "another beneficiary": forThem} {
		if _, _, err := e.File(ctx, c, signedIn(alice)); !errors.Is(err, desk.ErrIdempotencyReuse) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A new request is filed under the definitions now in force.
	if got := file(t, e, hardware("laptop-a"), signedIn(alice)); got.DefinitionRevision != 2 {
		t.Errorf("filed under revision %d", got.DefinitionRevision)
	}
	// The ticket keeps what it was filed under.
	now, err := e.Store.Ticket(ctx, first.ID)
	if err != nil || now.DefinitionRevision != 1 || now.TypeDigest != first.TypeDigest {
		t.Fatal(now, err)
	}
	if after == before {
		t.Fatal("the activation wrote nothing: the test proves nothing")
	}
}

func TestOpenedRunsWithTheFiling(t *testing.T) {
	e, s := newEngine(t)
	var opened []string
	e.Opened = func(_ context.Context, _ *desk.Tx, ticket *desk.Ticket) error {
		opened = append(opened, ticket.Key)
		return nil
	}
	got := file(t, e, incident(), signedIn(alice))
	if got.State != "open" || got.Kind != "incident" || !strings.HasPrefix(got.Key, "INC-") || got.Group != "licence-admins" ||
		!slices.Equal(opened, []string{got.Key}) {
		t.Errorf("%+v, opened %v", got, opened)
	}
	file(t, e, hardware("screen"), signedIn(alice))
	if len(opened) != 1 {
		t.Error("a ticket that awaits approval was reported open")
	}

	before := written(t, s)
	e.Opened = func(context.Context, *desk.Tx, *desk.Ticket) error { return errors.New("no") }
	if _, _, err := e.File(context.Background(), incident(), signedIn(alice)); err == nil {
		t.Fatal("the error was swallowed")
	}
	if after := written(t, s); strings.Fields(after)[0] != strings.Fields(before)[0] {
		t.Errorf("a failed hook left the ticket: %q then %q", before, after)
	}
}

// A line that nobody may decide stays requested, marked, and is reported.
func TestBlockedAtFiling(t *testing.T) {
	s := testdb.New(t)
	unchecked(t, s, 1, [3]string{"groups.yaml", "members: [admin.one@example.com, buyer.one@example.com]", "members: [buyer.one@example.com]"},
		[3]string{"types.yaml", "when: {lt: {amount: 50000}}, fallback: [purchasing, direction]", "when: {lt: {amount: 50000}}"})
	e := &desk.Engine{Store: &desk.Store{DB: s}}
	var told []string
	e.Blocked = func(_ context.Context, _ *desk.Tx, ticket *desk.Ticket, l desk.ApprovalLine) error {
		told = append(told, ticket.Key+" "+l.Group)
		return nil
	}
	got := file(t, e, hardware("screen"), signedIn(buyer1))
	if p := plan(t, e, got.ID); got.State != "awaiting_approval" || !slices.Equal(p, []string{"1 purchasing-under-500 requested BLOCKED"}) {
		t.Error(got.State, p)
	}
	if !slices.Equal(told, []string{got.Key + " purchasing-under-500"}) {
		t.Error("told", told)
	}
	var events []string
	if err := s.Pool.QueryRow(context.Background(), `SELECT array_agg(kind ORDER BY id) FROM desk_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(events, []string{"ticket.created", "approval.requested", "approval.blocked"}) {
		t.Error(events)
	}
}

func TestNothingToFileWithoutDefinitions(t *testing.T) {
	e := &desk.Engine{Store: &desk.Store{DB: testdb.New(t)}}
	if _, _, err := e.File(context.Background(), incident(), signedIn(alice)); !errors.Is(err, desk.ErrNoDefinitions) {
		t.Error(err)
	}
}

func TestSubmissionEnvelope(t *testing.T) {
	e, _ := newEngine(t)
	noWay, longKey := incident(), incident()
	noWay.Via = ""
	longKey.IdempotencyKey = strings.Repeat("k", 201)
	for field, sub := range map[string]desk.Submission{"via": noWay, "idempotency_key": longKey} {
		var bad *desk.InvalidForm
		_, _, err := e.File(context.Background(), sub, signedIn(alice))
		if !errors.As(err, &bad) || bad.Errors[0].Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}

// deviceType adds to the examples a type with an object field.
var deviceType = [3]string{"types.yaml", "types:\n", `types:
  - key: device-issue
    kind: request
    title: {en: Device issue}
    filing: {by: [everyone], on_behalf: [office-admin]}
    fields:
      - {key: device, kind: object, source: requester_devices, required: true, label: {en: Device}}
      - {key: what, kind: text, label: {en: What}}
`}

// devices is an inventory of a few addresses. Its reads are counted.
type devices struct {
	by    map[string][]desk.Device
	reads int
}

func (d *devices) Devices(_ context.Context, _ desk.Queryer, email string) ([]desk.Device, error) {
	d.reads++
	return d.by[email], nil
}

func (d *devices) Offered(_ context.Context, _ desk.Queryer, email, id string) (*desk.Device, error) {
	d.reads++
	for _, dev := range d.by[email] {
		if dev.ID == id {
			return &dev, nil
		}
	}
	return nil, nil
}

func (d *devices) People(context.Context, desk.Queryer, string) ([]desk.Person, error) {
	d.reads++
	return nil, nil
}

const (
	aliceLaptop = "0f8fad5b-d9cb-469f-a165-70867728950e"
	adminLaptop = "1f8fad5b-d9cb-469f-a165-70867728950e"
)

func deviceIssue(answer any) desk.Submission {
	return desk.Submission{Type: "device-issue", Via: desk.ViaPortal, Answers: map[string]any{"device": answer}}
}

// A device is chosen among those offered to the requester of the submission, whoever files
// it, and the ticket keeps a copy.
func TestObjectAnswerIsResolvedAtFiling(t *testing.T) {
	e, s := newEngine(t, deviceType)
	inv := &devices{by: map[string][]desk.Device{
		alice:  {{ID: aliceLaptop, Name: "lap-a", Model: "Laptop 14", OS: "Windows 11", Serial: "S1"}},
		admin1: {{ID: adminLaptop, Name: "lap-z"}},
	}}
	e.Inventory = inv
	ctx := context.Background()
	mine := map[string]any{"id": aliceLaptop}

	got := file(t, e, deviceIssue(mine), signedIn(alice))
	copied, _ := storedForm(t, s, got.ID)["device"].(map[string]any)
	if copied["id"] != aliceLaptop || copied["name"] != "lap-a" || copied["model"] != "Laptop 14" ||
		copied["os"] != "Windows 11" || copied["serial"] != "S1" || len(copied) != 5 {
		t.Fatalf("the ticket keeps %v", copied)
	}

	before := written(t, s)
	refused := map[string]struct {
		sub desk.Submission
		by  string
	}{
		"a forged identifier":       {deviceIssue(map[string]any{"id": "2f8fad5b-d9cb-469f-a165-70867728950e"}), alice},
		"a malformed identifier":    {deviceIssue(map[string]any{"id": "x"}), alice},
		"a device of somebody else": {deviceIssue(map[string]any{"id": adminLaptop}), alice},
		"the filer's, for another": {func() desk.Submission {
			s := deviceIssue(map[string]any{"id": adminLaptop})
			s.For = &desk.Beneficiary{Email: alice}
			return s
		}(), admin1},
		"a future colleague's": {func() desk.Submission {
			s := deviceIssue(mine)
			s.For = &desk.Beneficiary{Name: "N", ArrivalDate: "2030-01-01", Entity: "fr"}
			return s
		}(), admin1},
	}
	var messages []string
	for name, c := range refused {
		_, _, err := e.File(ctx, c.sub, signedIn(c.by))
		var bad *desk.InvalidForm
		if !errors.As(err, &bad) || len(bad.Errors) != 1 || bad.Errors[0].Field != "device" {
			t.Errorf("%s: %v", name, err)
			continue
		}
		messages = append(messages, bad.Errors[0].Message)
		if _, err := e.Preview(ctx, c.sub, signedIn(c.by)); !errors.As(err, &bad) {
			t.Errorf("%s: previewed: %v", name, err)
		}
	}
	for _, m := range messages {
		if m != messages[0] {
			t.Errorf("messages differ: %q, %q", m, messages[0])
		}
	}
	if written(t, s) != before {
		t.Error("a refusal wrote")
	}

	// Somebody who may file for Alice is offered Alice's devices, and nobody else's.
	for_ := deviceIssue(mine)
	for_.For = &desk.Beneficiary{Email: alice}
	pv, err := e.Preview(ctx, for_, signedIn(admin1))
	if err != nil || pv.Form["device"].(map[string]any)["name"] != "lap-a" {
		t.Fatalf("preview for Alice: %v, %v", pv, err)
	}
	onBehalf := file(t, e, for_, signedIn(admin1))
	if onBehalf.RequesterEmail != alice {
		t.Fatalf("requester %s", onBehalf.RequesterEmail)
	}
	// Somebody who may not is refused before the inventory is read.
	reads := inv.reads
	if _, _, err := e.File(ctx, for_, signedIn(buyer1)); !errors.Is(err, desk.ErrNotAllowed) || inv.reads != reads {
		t.Fatalf("not allowed: %v after %d reads", err, inv.reads-reads)
	}

	// Words are always taken, and read nothing.
	reads = inv.reads
	file(t, e, deviceIssue(map[string]any{"text": "the grey one"}), signedIn(alice))
	if inv.reads != reads {
		t.Error("words read the inventory")
	}
	// A plain form never reads it either.
	file(t, e, hardware("screen"), signedIn(alice))
	if inv.reads != reads {
		t.Error("a plain form read the inventory")
	}
}

// A retry of a filing returns its ticket when the device is no longer Alice's.
func TestObjectRetryAfterTheDeviceWentAbsent(t *testing.T) {
	e, s := newEngine(t, deviceType)
	inv := &devices{by: map[string][]desk.Device{alice: {{ID: aliceLaptop, Name: "lap-a"}}}}
	e.Inventory = inv
	sub := deviceIssue(map[string]any{"id": aliceLaptop})
	sub.IdempotencyKey = "once"
	first := file(t, e, sub, signedIn(alice))
	inv.by = nil
	before, reads := written(t, s), inv.reads
	got, created, err := e.File(context.Background(), sub, signedIn(alice))
	if err != nil || created || got.ID != first.ID {
		t.Fatal(got, created, err)
	}
	if written(t, s) != before || inv.reads != reads {
		t.Error("a retry wrote or read the inventory")
	}
	if copied := storedForm(t, s, first.ID)["device"].(map[string]any); copied["name"] != "lap-a" {
		t.Errorf("the copy is %v", copied)
	}
}
