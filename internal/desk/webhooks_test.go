package desk_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/desk/notify"
)

func receiver(t *testing.T, edit func(*notify.Webhook)) (*notify.FakeReceiver, *notify.Poster) {
	t.Helper()
	f := notify.NewFakeReceiver()
	t.Cleanup(f.Close)
	dir := t.TempDir()
	if err := f.WriteCA(filepath.Join(dir, "ca.pem")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := notify.Webhook{Name: "agents", URL: f.URL() + "/hook", Auth: notify.AuthHMAC, CAFile: filepath.Join(dir, "ca.pem"),
		Secret: collect.Secret("file:" + filepath.Join(dir, "secret"))}
	if edit != nil {
		edit(&h)
	}
	if err := notify.ValidateWebhooks([]notify.Webhook{h}); err != nil {
		t.Fatal(err)
	}
	p, err := notify.NewPoster(h)
	if err != nil {
		t.Fatal(err)
	}
	return f, p
}

type posted struct {
	ID, Event, Phase string
	OccurredAt       string `json:"occurred_at"`
	RunKey           string `json:"run_key"`
	Ticket           struct {
		Key, Kind, Type, State, URL string
		Version                     int
	}
}

func runKeys(t *testing.T, f *notify.FakeReceiver) []string {
	t.Helper()
	var out []string
	for _, p := range f.Posted() {
		var b posted
		if err := json.Unmarshal(p.Body, &b); err != nil {
			t.Fatal(err)
		}
		out = append(out, b.RunKey)
	}
	return out
}

func pass(t *testing.T, w *desk.Worker) {
	t.Helper()
	if err := w.Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWebhooksCarryIdentifiersAndAProof(t *testing.T) {
	const canary = "CANARY-91c2"
	e, _ := newEngine(t)
	signed, hmacHook := receiver(t, nil)
	bearer, bearerHook := receiver(t, func(h *notify.Webhook) { h.Name, h.Auth, h.Header = "other", notify.AuthBearer, "" })
	w := &desk.Worker{Engine: e, Webhooks: []*notify.Poster{hmacHook, bearerHook}, PublicURL: "https://desk.example.com"}
	tk := file(t, e, desk.Submission{Type: "other-purchase", Via: desk.ViaPortal,
		Answers: map[string]any{"what": canary, "estimate": float64(100)}}, signedIn(alice))
	pass(t, w)
	if _, err := decide(t, e, tk.ID, "technical-direction", desk.Approve, canary, signedIn(techLead)); err != nil {
		t.Fatal(err)
	}
	approve(t, e, tk.ID, "purchasing-under-500", buyer1)
	if _, err := e.CompleteTask(context.Background(), tk.ID, task(t, e, tk.ID, "record-purchase").ID, canary, viewer(admin1)); err != nil {
		t.Fatal(err)
	}
	pass(t, w)

	want := []string{tk.Key + ":created", tk.Key + ":approved", tk.Key + ":resolved"}
	if got := runKeys(t, signed); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got := runKeys(t, bearer); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	keys := map[string]bool{}
	for _, p := range signed.Posted() {
		var b posted
		if err := json.Unmarshal(p.Body, &b); err != nil {
			t.Fatal(err)
		}
		if p.Header.Get("X-Signature-256") != "sha256="+notify.Sign("s3cret", p.Body) || p.Header.Get("Authorization") != "" ||
			p.Header.Get("Content-Type") != "application/json" || p.Header.Get("Idempotency-Key") != b.ID || keys[b.ID] {
			t.Error(p.Header)
		}
		keys[b.ID] = true
		if strings.Contains(string(p.Body), canary) || strings.Contains(string(p.Body), "@") ||
			b.Ticket.Key != tk.Key || b.Ticket.Type != "other-purchase" || b.Ticket.Kind != "request" || b.Ticket.Version < 1 ||
			b.Ticket.URL != "https://desk.example.com/portal/tickets/"+tk.Key || b.Event != "ticket."+b.Phase || b.OccurredAt == "" {
			t.Error(string(p.Body))
		}
	}
	if got := bearer.Posted()[0].Header.Get("Authorization"); got != "Bearer s3cret" {
		t.Error(got)
	}
}

func TestWebhookFilters(t *testing.T) {
	e, _ := newEngine(t)
	byPhase, a := receiver(t, func(h *notify.Webhook) { h.Events = []string{"cancelled"} })
	byType, b := receiver(t, func(h *notify.Webhook) { h.Name, h.Types = "b", []string{"equipment-incident"} })
	byKind, c := receiver(t, func(h *notify.Webhook) { h.Name, h.Kinds = "c", []string{"incident"} })
	w := &desk.Worker{Engine: e, Webhooks: []*notify.Poster{a, b, c}, PublicURL: "https://desk.example.com"}
	request := file(t, e, licence("meetings-premium"), signedIn(alice))
	broken := file(t, e, incident(), signedIn(alice))
	if _, err := e.Cancel(context.Background(), request.ID, viewer(alice)); err != nil {
		t.Fatal(err)
	}
	pass(t, w)
	if got := runKeys(t, byPhase); !slices.Equal(got, []string{request.Key + ":cancelled"}) {
		t.Error(got)
	}
	for _, f := range []*notify.FakeReceiver{byType, byKind} {
		if got := runKeys(t, f); !slices.Equal(got, []string{broken.Key + ":created"}) {
			t.Error(got)
		}
	}
}

func TestWebhookRetriesAndRefusals(t *testing.T) {
	e, s := newEngine(t)
	f, hook := receiver(t, func(h *notify.Webhook) { h.Header = "X-Hook-Signature" })
	m := newMailer(t, e)
	m.Webhooks = []*notify.Poster{hook}
	now := func() { force(t, s, `UPDATE desk_outbox SET next_attempt_at = now() WHERE state = 'pending'`) }
	tk := file(t, e, incident(), signedIn(alice))
	m.pass()
	// A redirect is not followed, and is retried like any other answer.
	f.Answer(302)
	other := file(t, e, incident(), signedIn(alice))
	m.pass()
	f.Answer(401)
	now()
	m.pass()
	now()
	mailsOfRefusal := 0
	m.pass()
	for _, r := range m.smtp.Received() {
		if r.To == deskAdmin && strings.Contains(r.Subject, "webhook") {
			mailsOfRefusal++
			if !strings.Contains(r.Body, `"agents" answered 401`) {
				t.Error(r.Body)
			}
		}
	}
	if mailsOfRefusal != 1 {
		t.Error("told", mailsOfRefusal)
	}
	f.Answer(200)
	now()
	m.pass()
	got := f.Posted()
	var again []notify.Posted
	for _, p := range got {
		if p.Path != "/hook" {
			t.Error("followed to", p.Path)
		}
		if strings.Contains(string(p.Body), other.Key) {
			again = append(again, p)
		}
	}
	if len(got) != len(again)+1 || len(again) < 3 || !strings.Contains(string(got[0].Body), tk.Key) {
		t.Fatal(len(got), len(again))
	}
	for _, p := range again[1:] {
		if p.Header.Get("Idempotency-Key") != again[0].Header.Get("Idempotency-Key") || string(p.Body) != string(again[0].Body) ||
			p.Header.Get("X-Hook-Signature") != again[0].Header.Get("X-Hook-Signature") {
			t.Error("another request for the same delivery")
		}
	}
	// A destination taken out of the configuration gets nothing: its rows are given up.
	f.Answer(500)
	file(t, e, incident(), signedIn(alice))
	m.pass()
	m.Webhooks = nil
	now()
	m.pass()
	var dead int
	if err := s.Pool.QueryRow(context.Background(), `SELECT count(*) FROM desk_outbox WHERE state = 'dead' AND channel = 'webhook'`).
		Scan(&dead); err != nil || dead != 1 {
		t.Error(dead, err)
	}
}
