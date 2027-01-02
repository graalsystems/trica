package api_test

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/audit"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/deskapi"
	"github.com/graalsystems/trica/internal/reconcile"
)

// deskEnv is a server whose desk serves the example definitions, with principals that are
// people signed in (Interactive), which the other tests of the package never need. Every
// answer it gives is checked against the OpenAPI document.
type deskEnv struct {
	*env
	// dir is the definitions directory, which the administration reads.
	dir      string
	validate func(method, path, token, body string, r resp)
}

// person registers somebody signed in at a keyboard, who holds desk.use, and returns
// their token.
func (e *deskEnv) person(name string, edit ...func(*auth.Principal, *api.Grant)) string {
	email := name + "@example.com"
	p := &auth.Principal{Subject: "user:" + name, Kind: auth.KindUser, Email: email, Name: "N " + name, Interactive: true}
	g := api.Grant{Principal: api.Principal{Subject: name, Kind: api.KindUser, Email: email, Name: p.Name, Interactive: true, Credential: p},
		Actions: []string{api.ActionDeskUse}}
	for _, f := range edit {
		f(p, &g)
	}
	tok := "t-desk-" + g.Principal.Subject
	e.auth.Tokens[tok] = g
	return tok
}

func newDeskEnv(t *testing.T) *deskEnv { return newDeskEnvWith(t, nil, "") }

// newDeskEnvWith serves the example definitions and, when extra is not empty, a file of
// more types; inv stands for the inventory.
func newDeskEnvWith(t *testing.T, inv desk.Inventory, extra string) *deskEnv {
	t.Helper()
	var engine *desk.Engine
	dir := t.TempDir()
	e := &deskEnv{dir: dir, env: newEnv(t, reconcile.Policy{}, func(c *api.Config) {
		engine = &desk.Engine{Store: &desk.Store{DB: c.Engine.Store}, Inventory: inv}
		loader := &desk.Loader{Store: engine.Store, Dir: dir, Audit: &audit.Log{Store: c.Engine.Store}, OnActivate: engine.Reassess}
		c.Desk = deskapi.New(engine, desk.ViaAPI, deskapi.Admin{Loader: loader})
	})}
	for _, name := range []string{"catalogs.yaml", "groups.yaml", "types.yaml"} {
		raw, err := os.ReadFile(filepath.Join("../../docs/examples/desk", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if extra != "" {
		if err := os.WriteFile(filepath.Join(dir, "more.yaml"), []byte("format: trica-desk\nversion: 1\n"+extra), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l := &desk.Loader{Store: engine.Store, Dir: dir, Audit: &audit.Log{Store: e.st}}
	if _, err := l.Load(context.Background(), "system:test"); err != nil {
		t.Fatal(err)
	}
	raw, _ := openAPIDoc(t, e.env)
	v := newDocValidator(t, raw)
	e.validate = func(method, path, token, body string, r resp) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res := &http.Response{StatusCode: r.Status, Header: r.Header, Body: io.NopCloser(strings.NewReader(string(r.Body))), Request: req}
		if ok, errs := v.ValidateHttpResponse(req, res); !ok {
			for _, ve := range errs {
				t.Errorf("answer %d to %s %s breaks the document: %s: %s\n%s", r.Status, method, path, ve.Message, ve.Reason, r.Body)
			}
		}
	}
	return e
}

// call makes a request, checks the status and the document, and decodes into out.
func (e *deskEnv) call(method, path, token, body string, status int, out any) resp {
	e.t.Helper()
	var in any
	if body != "" {
		in = body
	}
	r := e.do(method, "/api/v1/desk"+path, token, in)
	if r.Status != status {
		e.t.Fatalf("%s %s: %d, want %d: %s", method, path, r.Status, status, r.Body)
	}
	e.validate(method, "/api/v1/desk"+path, token, body, r)
	if out != nil {
		r.json(e.t, out)
	}
	return r
}

func (e *deskEnv) refused(method, path, token, body string, status int, slug string) api.Problem {
	e.t.Helper()
	r := e.call(method, path, token, body, status, nil)
	return wantProblem(e.t, r, status, slug)
}

const screen = `{"type":"standard-hardware","answers":{"item":"screen","reason":"replacement","entity":"fr","old_device":"%s"}}`

func screenBody(old string) string { return strings.Replace(screen, "%s", old, 1) }

func TestDeskCatalogueAndPreview(t *testing.T) {
	e := newDeskEnv(t)
	some := e.person("some.one")
	var cat api.DeskCatalogue
	e.call("GET", "/types", some, "", 200, &cat)
	if cat.Revision != 1 || len(cat.Types) != 4 || cat.Types[0].Key != "standard-hardware" || !cat.Types[0].MayFile || cat.Types[0].MayFileForOthers {
		t.Fatalf("catalogue: %+v", cat)
	}
	var office api.DeskCatalogue
	e.call("GET", "/types", e.person("admin.one"), "", 200, &office)
	if !office.Types[0].MayFileForOthers {
		t.Errorf("office admin files for others: %+v", office.Types[0])
	}
	var typ api.DeskType
	e.call("GET", "/types/standard-hardware", some, "", 200, &typ)
	if typ.AmountFrom != "item" || typ.Fields[0].Key != "item" || len(typ.Fields[0].Choices) < 2 || typ.Fields[0].Choices[0].PriceCents == nil {
		t.Errorf("type: %+v", typ)
	}
	e.refused("GET", "/types/nothing", some, "", 404, "not-found")

	var preview api.DeskPreview
	e.call("POST", "/tickets/preview", some, screenBody(""), 200, &preview)
	if preview.State != "awaiting_approval" || len(preview.Approvals) != 1 || preview.Approvals[0].Holder != "purchasing-under-500" ||
		preview.AmountCents == nil || *preview.AmountCents != 30000 {
		t.Errorf("preview: %+v", preview)
	}
	small := api.DeskText{"en": "Small purchases", "fr": "Petits achats"}
	if line := preview.Approvals[0]; preview.TitleText["fr"] != "Matériel standard: Écran" || preview.TitleText["en"] != preview.Title ||
		!maps.Equal(line.GroupLabel, small) || !maps.Equal(line.HolderLabel, small) {
		t.Errorf("preview words: %v %+v", preview.TitleText, line)
	}
	var list api.Page[api.DeskTicketSummary]
	e.call("GET", "/tickets?scope=visible", some, "", 200, &list)
	if list.Total != 0 || len(e.aud.Entries()) != 0 {
		t.Errorf("a preview wrote: %d tickets, %d audit entries", list.Total, len(e.aud.Entries()))
	}
	p := e.refused("POST", "/tickets/preview", some, `{"type":"standard-hardware","answers":{"item":"nothing"}}`, 422, "invalid-form")
	if len(p.Errors) == 0 || p.Errors[0].Field != "item" {
		t.Errorf("errors: %+v", p.Errors)
	}
	e.refused("POST", "/tickets", some, `{"type":"nothing","answers":{}}`, 422, "unknown-type")
	e.refused("POST", "/tickets", some, `{`, 400, "invalid-request")
}

func TestDeskPurchaseOverREST(t *testing.T) {
	e := newDeskEnv(t)
	some, approver, stranger := e.person("some.one"), e.person("buyer.one"), e.person("nobody.else")

	var first, again api.DeskTicket
	body := `{"type":"standard-hardware","idempotency_key":"k1","answers":{"item":"screen","reason":"replacement","entity":"fr","old_device":"CANARY-answer"}}`
	e.call("POST", "/tickets", some, body, 201, &first)
	e.call("POST", "/tickets", some, body, 200, &again)
	if first.ID != again.ID || first.State != "awaiting_approval" || first.FiledVia != "api" || !strings.HasPrefix(first.Key, "REQ-") {
		t.Fatalf("filed: %+v then %s", first, again.ID)
	}
	e.refused("POST", "/tickets", some, strings.Replace(body, "replacement", "change", 1), 409, "idempotency-reuse")

	// Who sees it, by identifier or key; anybody else finds nothing.
	for _, ref := range []string{first.ID, first.Key} {
		e.call("GET", "/tickets/"+ref, some, "", 200, nil)
		e.call("GET", "/tickets/"+ref, approver, "", 200, nil)
		e.refused("GET", "/tickets/"+ref, stranger, "", 404, "not-found")
	}
	e.refused("GET", "/tickets/REQ-999999", some, "", 404, "not-found")
	e.refused("GET", "/tickets/x", some, "", 404, "not-found")

	var mine, seen api.DeskTicket
	e.call("GET", "/tickets/"+first.Key, some, "", 200, &mine)
	e.call("GET", "/tickets/"+first.Key, approver, "", 200, &seen)
	line := mine.Approvals[0]
	if line.MayDecide || !slices.Contains(mine.Allowed, "cancel") || slices.Contains(mine.Allowed, "decide") ||
		!slices.Contains(mine.Blocked, api.DeskBlocked{Action: "decide", Reason: "not-eligible"}) {
		t.Errorf("the requester: %+v %+v", mine.Allowed, mine.Blocked)
	}
	if !seen.Approvals[0].MayDecide || !slices.Contains(seen.Allowed, "decide") || !slices.Contains(seen.Allowed, "comment_internal") ||
		!slices.Contains(seen.Blocked, api.DeskBlocked{Action: "cancel", Reason: "not-allowed"}) {
		t.Errorf("the approver: %+v %+v", seen.Allowed, seen.Blocked)
	}

	decision := "/tickets/" + first.ID + "/approvals/" + line.ID + "/decision"
	approve := `{"verdict":"approve","reason":"CANARY-reason"}`
	e.refused("POST", decision, some, approve, 403, "not-eligible")
	e.refused("POST", decision, stranger, approve, 404, "not-found")

	// Only a person at a keyboard decides, whatever the address and the rights.
	programs := map[string]string{
		"an API token": e.person("token", func(p *auth.Principal, g *api.Grant) {
			p.Kind, p.Email, p.Interactive = auth.KindToken, "", false
			g.Principal.Kind, g.Principal.Interactive = api.KindToken, false
		}),
		"a client-credentials token": e.person("client", func(p *auth.Principal, g *api.Grant) {
			p.Email, p.Interactive, g.Principal.Interactive = "", false, false
		}),
		"a token exchanged for the approver": e.person("exchanged", func(p *auth.Principal, g *api.Grant) {
			p.Email, p.Interactive, p.Delegated, g.Principal.Interactive = "buyer.one@example.com", false, true, false
		}),
		"another client of the approver": e.person("other-client", func(p *auth.Principal, g *api.Grant) {
			p.Email, p.Interactive, g.Principal.Interactive = "buyer.one@example.com", false, false
		}),
	}
	for name, tok := range programs {
		t.Log(name)
		e.refused("POST", decision, tok, approve, 403, "human-only")
	}

	// The same thing asked again by the same person is flagged to the approver only.
	var second api.DeskTicket
	e.call("POST", "/tickets", some, screenBody(""), 201, &second)
	if len(second.Duplicates) != 0 {
		t.Errorf("the requester is told of duplicates: %+v", second.Duplicates)
	}
	var inbox api.DeskInbox
	e.call("GET", "/approvals", approver, "", 200, &inbox)
	if len(inbox.Items) != 2 || inbox.Items[0].Ticket.Key != first.Key || !inbox.Items[0].Approval.MayDecide ||
		len(inbox.Items[0].Duplicates) != 1 || inbox.Items[0].Duplicates[0].Key != second.Key {
		t.Fatalf("inbox: %+v", inbox)
	}
	if w := inbox.Items[0]; w.Ticket.TitleText["fr"] != "Matériel standard: Écran" || w.Approval.GroupLabel["fr"] != "Petits achats" ||
		w.Approval.HolderLabel["fr"] != "Petits achats" || seen.TitleText["fr"] != "Matériel standard: Écran" ||
		seen.Approvals[0].HolderLabel["fr"] != "Petits achats" {
		t.Errorf("words: %+v %+v", w, seen.Approvals[0])
	}
	var filed api.Page[api.DeskTicketSummary]
	e.call("GET", "/tickets", some, "", 200, &filed)
	if len(filed.Items) != 2 || filed.Items[0].TitleText["fr"] != "Matériel standard: Écran" || filed.Items[0].Title != "Standard hardware: Screen" {
		t.Errorf("list words: %+v", filed.Items)
	}
	var none api.DeskInbox
	e.call("GET", "/approvals", some, "", 200, &none)
	if len(none.Items) != 0 {
		t.Errorf("the requester's inbox: %+v", none)
	}

	e.refused("POST", decision, approver, `{"verdict":"reject"}`, 422, "invalid-form")
	var decided api.DeskTicket
	e.call("POST", decision, approver, approve, 200, &decided)
	if decided.State != "open" || decided.Approvals[0].State != "approved" || len(decided.Tasks) == 0 || decided.Tasks[0].Key != "record-purchase" {
		t.Errorf("decided: %+v", decided)
	}
	var queue api.DeskQueue
	office := e.person("admin.one")
	e.call("GET", "/tasks", office, "", 200, &queue)
	if len(queue.Items) == 0 || queue.Items[0].Task.GroupLabel["fr"] != "Administration" || decided.Tasks[0].GroupLabel["fr"] != "Administration" ||
		queue.Items[0].Ticket.TitleText["fr"] != "Matériel standard: Écran" {
		t.Errorf("work words: %+v", queue.Items)
	}
	e.refused("POST", decision, approver, approve, 409, "already-decided")

	// Comments: the requester reads the public ones.
	comments := "/tickets/" + first.Key + "/comments"
	var c api.DeskComment
	e.call("POST", comments, some, `{"body":"CANARY-comment","idempotency_key":"c1"}`, 201, &c)
	e.call("POST", comments, some, `{"body":"CANARY-comment","idempotency_key":"c1"}`, 200, &c)
	e.call("POST", comments, e.person("admin.two"), `{"body":"CANARY-internal","visibility":"internal"}`, 201, nil)
	e.refused("POST", comments, some, `{"body":"x","visibility":"internal"}`, 403, "not-allowed")
	e.refused("POST", comments, stranger, `{"body":"x"}`, 404, "not-found")
	e.refused("POST", comments, some, `{"body":" "}`, 422, "invalid-form")
	e.call("GET", "/tickets/"+first.ID, some, "", 200, &mine)
	if len(mine.Comments) != 1 || mine.Comments[0].Body != "CANARY-comment" {
		t.Errorf("the requester reads %+v", mine.Comments)
	}
	e.call("GET", "/tickets/"+first.ID, e.person("admin.two"), "", 200, &seen)
	if len(seen.Comments) != 2 {
		t.Errorf("the office reads %+v", seen.Comments)
	}

	// Lists: mine, and what one may see.
	var list api.Page[api.DeskTicketSummary]
	e.call("GET", "/tickets", some, "", 200, &list)
	if list.Total != 2 || list.Items[0].Key != second.Key {
		t.Errorf("mine: %+v", list)
	}
	e.call("GET", "/tickets", approver, "", 200, &list)
	if list.Total != 0 {
		t.Errorf("the approver filed nothing: %+v", list)
	}
	e.call("GET", "/tickets?scope=visible&state=open&limit=1", approver, "", 200, &list)
	if list.Total != 1 || list.Items[0].Key != first.Key {
		t.Errorf("visible and open: %+v", list)
	}
	e.refused("GET", "/tickets?state=nothing", some, "", 400, "invalid-request")
	e.refused("GET", "/tickets?scope=all", some, "", 400, "invalid-request")

	// Cancel: the requester only.
	cancel := "/tickets/" + second.Key + "/cancel"
	e.refused("POST", cancel, approver, "", 403, "not-allowed")
	e.refused("POST", cancel, stranger, "", 404, "not-found")
	var cancelled api.DeskTicket
	e.call("POST", cancel, some, "", 200, &cancelled)
	if cancelled.State != "cancelled" || slices.Contains(cancelled.Allowed, "cancel") {
		t.Errorf("cancelled: %+v", cancelled)
	}
	e.refused("POST", cancel, some, "", 409, "invalid-transition")

	// What people wrote is in neither record that cannot be erased.
	for _, a := range e.aud.Entries() {
		if s := strings.ToLower(a.Action + " " + a.Target + " " + a.Actor + " " + jsonString(t, a.Details)); strings.Contains(s, "canary") {
			t.Errorf("audit holds text: %s", s)
		}
	}
	var held int
	if err := e.st.Pool.QueryRow(context.Background(), `SELECT count(*) FROM desk_events WHERE data::text ILIKE '%canary%'`).Scan(&held); err != nil || held != 0 {
		t.Errorf("desk_events holds text: %d %v", held, err)
	}
	decisions := 0
	for _, a := range e.aud.Entries() {
		if a.Action == "desk.approval.decide" && a.Outcome == api.OutcomeDenied {
			decisions++
		}
	}
	if decisions != 5 {
		t.Errorf("%d refused decisions audited, want 5", decisions)
	}
}

func TestDeskMe(t *testing.T) {
	e := newDeskEnv(t)
	var me api.Me
	e.get("/api/v1/me", e.person("buyer.one")).json(t, &me)
	if me.Desk == nil || !slices.Equal(me.Desk.Groups, []string{"purchasing", "purchasing-under-500"}) {
		t.Errorf("me: %+v", me.Desk)
	}
	me = api.Me{}
	e.get("/api/v1/me", tokAdmin).json(t, &me)
	if me.Desk != nil {
		t.Errorf("without desk.use: %+v", me.Desk)
	}
}

// A server without a desk has its routes, which find nothing.
func TestDeskOffAnswersNotFound(t *testing.T) {
	e := newEnv(t, reconcile.Policy{})
	tok := e.grantOnly(api.ActionDeskUse)
	for _, path := range []string{"/types", "/types/x", "/tickets", "/tickets/REQ-000001", "/approvals"} {
		wantProblem(t, e.get("/api/v1/desk"+path, tok), 404, "not-found")
	}
}

func jsonString(t testing.TB, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The catalogue carries the categories, the keywords and the general type; what a person may
// file is still decided by the server, whatever the categories declare.
func TestDeskCatalogueCategories(t *testing.T) {
	e := newDeskEnv(t)
	root := e.deskAdmin("root")
	edit := func(file, old, new string) {
		t.Helper()
		path := filepath.Join(e.dir, file)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), old) {
			t.Fatalf("%s does not hold %q", file, old)
		}
		if err := os.WriteFile(path, []byte(strings.Replace(string(raw), old, new, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	edit("groups.yaml", "revision: 1", "revision: 2")
	edit("types.yaml", "types:\n", `categories:
  - {key: hardware, title: {en: Hardware, fr: Matériel}, description: {en: Devices}, icon: laptop}
  - {key: software, title: {en: Software}, icon: key}
  - {key: unused, title: {en: Unused}, icon: star}
types:
`)
	edit("types.yaml", "  - key: standard-hardware\n    kind: request\n", "  - key: standard-hardware\n    kind: request\n    category: hardware\n    keywords: {en: [laptop], fr: [ordinateur]}\n")
	edit("types.yaml", "  - key: other-purchase\n    kind: request\n", "  - key: other-purchase\n    kind: request\n    general: true\n")
	// Only the office may file the licences: the category stays declared for everybody.
	edit("types.yaml", "  - key: software-licence\n    kind: request\n    title: {en: Software licence, fr: Licence logicielle}\n    filing: {by: [everyone], on_behalf: [office-admin]}\n",
		"  - key: software-licence\n    kind: request\n    category: software\n    title: {en: Software licence, fr: Licence logicielle}\n    filing: {by: [office-admin]}\n")
	var reload api.DeskReload
	e.call("POST", "/admin/definitions/reload", root, "", 200, &reload)
	if !reload.Activated {
		t.Fatalf("reload: %+v", reload)
	}

	var cat api.DeskCatalogue
	e.call("GET", "/types", e.person("some.one"), "", 200, &cat)
	if len(cat.Categories) != 3 || cat.Categories[0].Key != "hardware" || cat.Categories[1].Key != "software" || cat.Categories[2].Key != "unused" ||
		cat.Categories[0].Title["fr"] != "Matériel" || cat.Categories[0].Icon != "laptop" || cat.Categories[0].Description["en"] != "Devices" {
		t.Fatalf("categories: %+v", cat.Categories)
	}
	byKey := map[string]api.DeskTypeRef{}
	for _, ty := range cat.Types {
		byKey[ty.Key] = ty
	}
	if _, ok := byKey["software-licence"]; ok {
		t.Errorf("a type this person may not file is listed: %+v", cat.Types)
	}
	if hw := byKey["standard-hardware"]; hw.Category != "hardware" || !slices.Equal(hw.Keywords["fr"], []string{"ordinateur"}) || hw.General {
		t.Errorf("standard-hardware: %+v", hw)
	}
	if other := byKey["other-purchase"]; !other.General || other.Category != "" || other.Keywords == nil {
		t.Errorf("other-purchase: %+v", other)
	}
	var detail api.DeskType
	e.call("GET", "/types/standard-hardware", e.person("some.one"), "", 200, &detail)
	if detail.Category != "hardware" {
		t.Errorf("the type's own page: %+v", detail.DeskTypeRef)
	}
	var office api.DeskCatalogue
	e.call("GET", "/types", e.person("admin.one"), "", 200, &office)
	if !slices.ContainsFunc(office.Types, func(ty api.DeskTypeRef) bool { return ty.Key == "software-licence" && ty.Category == "software" }) {
		t.Errorf("the office does not see the licences: %+v", office.Types)
	}
}
