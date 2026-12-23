package glpi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/graalsystems/trica/internal/collect"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func setup(t *testing.T, edit ...func(*Config)) (*FakeGLPI, *Client) {
	t.Helper()
	f, err := NewFake()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	cfg := f.Config()
	for _, e := range edit {
		e(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func ticket() NewTicket {
	return NewTicket{Reference: "DSK-12/1", Title: "A laptop", Body: "One laptop\nfor <someone> & co"}
}

func count(f *FakeGLPI, op string) int {
	n := 0
	for _, r := range f.Requests() {
		if r.Op == op {
			n++
		}
	}
	return n
}

func TestCreateReadAndClose(t *testing.T) {
	entity := 0
	f, c := setup(t, func(cfg *Config) { cfg.Category = 7; cfg.Entity = &entity })
	ctx := context.Background()
	got, err := c.CreateTicket(ctx, ticket())
	if err != nil || got.Existing || got.ID != 1 {
		t.Fatalf("create: %+v, %v", got, err)
	}
	held := f.Tickets()[0]
	if held.Title != "[DSK-12/1] A laptop" || held.Content != "One laptop<br>for &lt;someone&gt; &amp; co" || held.Category != 7 || held.Entity != 0 {
		t.Fatalf("ticket held: %+v", held)
	}
	read, err := c.GetTicket(ctx, got.ID)
	if err != nil || read != (Ticket{ID: 1, Code: 1, State: StateNew}) {
		t.Fatalf("get: %+v, %v", read, err)
	}
	again, err := c.CreateTicket(ctx, ticket())
	if err != nil || !again.Existing || again.ID != got.ID || len(f.Tickets()) != 1 {
		t.Fatalf("second create: %+v, %v", again, err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if open, opened := f.Sessions(); open != 0 || opened != 1 {
		t.Fatalf("sessions: %d open, %d opened", open, opened)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatalf("closing twice: %v", err)
	}
	for _, r := range f.Requests() {
		if r.TokenInURL {
			t.Errorf("a token in the URL of %s", r.Op)
		}
	}
}

func TestCategoryOfTheRequestWins(t *testing.T) {
	f, c := setup(t, func(cfg *Config) { cfg.Category = 7 })
	in := ticket()
	in.Category = 9
	if _, err := c.CreateTicket(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got := f.Tickets()[0].Category; got != 9 {
		t.Fatalf("category %d", got)
	}
}

func TestExpiredSessionIsReopenedOnce(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	got, err := c.CreateTicket(ctx, ticket())
	if err != nil {
		t.Fatal(err)
	}
	f.ExpireSessions()
	if _, err := c.GetTicket(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if _, opened := f.Sessions(); opened != 2 {
		t.Fatalf("opened %d sessions", opened)
	}

	// The session expires between the search and the creation.
	f.Status(opCreate, http.StatusUnauthorized, 1)
	in := ticket()
	in.Reference = "DSK-13/1"
	if _, err := c.CreateTicket(ctx, in); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Tickets()); n != 2 {
		t.Fatalf("%d tickets", n)
	}

	// A 401 that stays is reported after one retry.
	f.Status(opGet, http.StatusUnauthorized, -1)
	before := count(f, opGet)
	_, err = c.GetTicket(ctx, got.ID)
	if !errors.Is(err, ErrUnauthorized) || count(f, opGet)-before != 2 {
		t.Fatalf("after %d attempts: %v", count(f, opGet)-before, err)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCloseOfAnExpiredSession(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	if _, _, err := c.FindByReference(ctx, "DSK-1"); err != nil {
		t.Fatal(err)
	}
	f.ExpireSessions()
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestLostCreationAnswerMakesNoDuplicate(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	f.LoseCreateAnswers(1)
	_, err := c.CreateTicket(ctx, ticket())
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("lost answer: %v", err)
	}
	if n := len(f.Tickets()); n != 1 {
		t.Fatalf("%d tickets after the lost answer", n)
	}
	got, err := c.CreateTicket(ctx, ticket())
	if err != nil || !got.Existing || got.ID != 1 {
		t.Fatalf("retry: %+v, %v", got, err)
	}
	if len(f.Tickets()) != 1 || count(f, opCreate) != 1 {
		t.Fatalf("%d tickets, %d creations sent", len(f.Tickets()), count(f, opCreate))
	}
}

func TestUnreadableCreationAnswerMakesNoDuplicate(t *testing.T) {
	for _, body := range []string{"<html>maintenance</html>", `{"message":"ok"}`, `{"id":0}`} {
		f, c := setup(t)
		ctx := context.Background()
		f.Body(opCreate, body)
		if _, err := c.CreateTicket(ctx, ticket()); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: %v", body, err)
		}
		f.Body(opCreate, "")
		if got, err := c.CreateTicket(ctx, ticket()); err != nil || !got.Existing || len(f.Tickets()) != 1 {
			t.Fatalf("%s: retry: %+v, %v", body, got, err)
		}
	}
}

func TestConcurrentCreationsMakeOneTicket(t *testing.T) {
	f, c := setup(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := c.CreateTicket(context.Background(), ticket()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(f.Tickets()); n != 1 {
		t.Fatalf("%d tickets", n)
	}
}

// A search that cannot be read must never be taken for "no such ticket".
func TestFailedSearchCreatesNothing(t *testing.T) {
	cases := map[string]struct {
		body   string
		status int
		want   error
	}{
		"html":     {body: "<html></html>", want: ErrUnreadable},
		"empty":    {body: "{}", want: ErrUnreadable},
		"no data":  {body: `{"totalcount":3}`, want: ErrUnreadable},
		"bad row":  {body: `{"totalcount":1,"data":[{"1":"x"}]}`, want: ErrUnreadable},
		"500":      {status: 500, want: ErrServer},
		"403":      {status: 403, want: ErrRejected},
		"redirect": {status: 302, want: ErrUnreadable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, c := setup(t)
			if tc.status != 0 {
				f.Status(opSearch, tc.status, -1)
			}
			f.Body(opSearch, tc.body)
			_, err := c.CreateTicket(context.Background(), ticket())
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v", err)
			}
			if count(f, opCreate) != 0 {
				t.Fatal("a creation was sent")
			}
		})
	}
}

// More results than the client reads is a failure, not an absence.
func TestEndlessSearchCreatesNothing(t *testing.T) {
	f, c := setup(t)
	for range maxPages + 1 {
		f.AddTicket(FakeTicket{Title: "[DSK-12/1] one of many"})
	}
	f.PageLimit(1)
	if _, err := c.CreateTicket(context.Background(), ticket()); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("got %v", err)
	}
	if count(f, opCreate) != 0 {
		t.Fatal("a creation was sent")
	}
}

func TestPagedSearch(t *testing.T) {
	f, c := setup(t)
	want := f.AddTicket(FakeTicket{Title: "Re: [DSK-12/1] the one"})
	for range 120 {
		f.AddTicket(FakeTicket{Title: "[DSK-12/1] a copy made by hand"})
	}
	for _, limit := range []int{0, 7} {
		f.PageLimit(limit)
		before := count(f, opSearch)
		id, found, err := c.FindByReference(context.Background(), "DSK-12/1")
		if err != nil || !found || id != want {
			t.Fatalf("limit %d: %d %v %v", limit, id, found, err)
		}
		if n := count(f, opSearch) - before; n < 3 {
			t.Fatalf("limit %d: %d pages", limit, n)
		}
	}
}

func TestReferenceIsMatchedExactly(t *testing.T) {
	f, c := setup(t)
	f.AddTicket(FakeTicket{Title: "[DSK-12/10] another"})
	f.AddTicket(FakeTicket{Title: "DSK-12/1 without brackets"})
	in := ticket()
	in.Title = "like [DSK-99/1]"
	if _, err := c.CreateTicket(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got := f.Tickets()[2].Title; got != "[DSK-12/1] like (DSK-99/1)" {
		t.Fatalf("title %q", got)
	}
	if _, found, err := c.FindByReference(context.Background(), "DSK-99/1"); err != nil || found {
		t.Fatalf("a subject passed for a reference: %v", err)
	}
}

func TestStates(t *testing.T) {
	f, c := setup(t)
	id := f.AddTicket(FakeTicket{Title: "x"})
	for _, tc := range []struct {
		status any
		code   int
		want   State
	}{
		{1, 1, StateNew}, {2, 2, StateInProgress}, {3, 3, StateInProgress}, {4, 4, StateWaiting},
		{5, 5, StateSolved}, {6, 6, StateClosed}, {10, 10, StateApproval}, {"2", 2, StateInProgress},
		{42, 42, StateUnknown}, {0, 0, StateUnknown}, {"later", 0, StateUnknown},
	} {
		f.SetStatus(id, tc.status)
		got, err := c.GetTicket(context.Background(), id)
		if err != nil || got.Code != tc.code || got.State != tc.want {
			t.Errorf("status %v: %+v, %v", tc.status, got, err)
		}
	}
}

func TestTypedErrors(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	_, err := c.GetTicket(ctx, 404)
	var e *Error
	if !errors.Is(err, ErrNotFound) || !errors.Is(err, ErrRejected) || !errors.As(err, &e) ||
		e.Status != 404 || e.Code != "ERROR_ITEM_NOT_FOUND" || strings.Contains(err.Error(), "SECRET-BODY-MARKER") {
		t.Fatalf("404: %v", err)
	}
	f.Status(opGet, 500, 1)
	if _, err := c.GetTicket(ctx, 1); !errors.Is(err, ErrServer) || errors.Is(err, ErrRejected) {
		t.Fatalf("500: %v", err)
	}
	for _, body := range []string{"nonsense", `{"id":2,"status":1}`, `{"status":1}`} {
		id := f.AddTicket(FakeTicket{Title: "x"})
		f.Body(opGet, body)
		if _, err := c.GetTicket(ctx, id+100); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown ticket: %v", err)
		}
		if _, err := c.GetTicket(ctx, 1); !errors.Is(err, ErrUnreadable) {
			t.Fatalf("%s: %v", body, err)
		}
	}
	f.Body(opGet, strings.Repeat("x", maxBody+1))
	if _, err := c.GetTicket(ctx, 1); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("oversized: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	f, c := setup(t, func(cfg *Config) { cfg.Timeout = 200 * time.Millisecond })
	f.Delay(opCreate, time.Minute)
	_, err := c.CreateTicket(context.Background(), ticket())
	if !errors.Is(err, ErrUnreachable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestRefusedCredentials(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(bad, []byte("wrong-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, c := setup(t, func(cfg *Config) { cfg.UserToken = collect.Secret("file:" + bad) })
	if _, err := c.CreateTicket(context.Background(), ticket()); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("user token: %v", err)
	}
	_, c = setup(t, func(cfg *Config) { cfg.AppToken = collect.Secret("file:" + bad) })
	if _, err := c.CreateTicket(context.Background(), ticket()); !errors.Is(err, ErrRejected) {
		t.Fatalf("app token: %v", err)
	}
}

func TestTokenFiles(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []collect.Secret{"file:/nonexistent/token", collect.Secret("file:" + empty), "a-pasted-token"} {
		for _, edit := range []func(*Config){
			func(cfg *Config) { cfg.AppToken = ref },
			func(cfg *Config) { cfg.UserToken = ref },
		} {
			f, c := setup(t, edit)
			_, err := c.CreateTicket(context.Background(), ticket())
			if err == nil || strings.Contains(err.Error(), "a-pasted-token") || len(f.Requests()) != 0 {
				t.Fatalf("%s: %v", ref, err)
			}
		}
	}
}

func TestOpeningAnswerWithoutSession(t *testing.T) {
	f, c := setup(t)
	f.Body(opInit, `{}`)
	if _, err := c.GetTicket(context.Background(), 1); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("got %v", err)
	}
}

func TestCloseReportsAFailure(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	for _, arm := range []func(){
		func() { f.Status(opKill, 500, 1) },
		func() { f.Delay(opKill, time.Minute) },
	} {
		if _, _, err := c.FindByReference(ctx, "DSK-1"); err != nil {
			t.Fatal(err)
		}
		arm()
		short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		err := c.Close(short)
		cancel()
		if err == nil {
			t.Fatal("no error")
		}
	}
}

func TestCancelledWhileAnotherCreates(t *testing.T) {
	_, c := setup(t)
	c.creating <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.CreateTicket(ctx, ticket()); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestInvalidRequestsSendNothing(t *testing.T) {
	f, c := setup(t)
	ctx := context.Background()
	for _, in := range []NewTicket{
		{Title: "x"},
		{Reference: "a b", Title: "x"},
		{Reference: "[x]", Title: "x"},
		{Reference: "DSK-1", Title: " \n "},
		{Reference: "DSK-1", Title: "x", Category: -1},
	} {
		if _, err := c.CreateTicket(ctx, in); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, _, err := c.FindByReference(ctx, "%"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("find: %v", err)
	}
	if _, err := c.GetTicket(ctx, 0); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("get: %v", err)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("something was sent")
	}
}

func TestLongTitleKeepsTheReference(t *testing.T) {
	got := title("DSK-1", strings.Repeat("é\t", 400))
	if !strings.HasPrefix(got, "[DSK-1] é é") || utf8.RuneCountInString(got) != maxTitle {
		t.Fatalf("%q", got)
	}
}

func TestNewRefusesBadConfigurations(t *testing.T) {
	neg := -1
	good := Config{BaseURL: "https://helpdesk.example.com/apirest.php", AppToken: "file:a", UserToken: "file:u"}
	if _, err := New(good); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Config){
		"http":     func(c *Config) { c.BaseURL = "http://helpdesk.example.com/apirest.php" },
		"user":     func(c *Config) { c.BaseURL = "https://u:p@helpdesk.example.com" },
		"query":    func(c *Config) { c.BaseURL += "?a=1" },
		"empty":    func(c *Config) { c.BaseURL = "" },
		"no app":   func(c *Config) { c.AppToken = "" },
		"no user":  func(c *Config) { c.UserToken = "" },
		"category": func(c *Config) { c.Category = -1 },
		"entity":   func(c *Config) { c.Entity = &neg },
	} {
		cfg := good
		edit(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Nothing of a ticket's text, and no token, reaches the logs or an error.
func TestLogsAndErrorsCarryNoContent(t *testing.T) {
	logs := &syncBuffer{}
	f, c := setup(t, func(cfg *Config) {
		cfg.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	ctx := context.Background()
	in := NewTicket{Reference: "DSK-7/1", Title: "CANARY-TITLE", Body: "CANARY-BODY"}
	var errs []string
	note := func(_ Created, err error) {
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	f.LoseCreateAnswers(1)
	note(c.CreateTicket(ctx, in))
	f.AddTicket(FakeTicket{Title: "[DSK-7/1] CANARY-OTHER"})
	f.ExpireSessions()
	note(c.CreateTicket(ctx, in))
	in.Reference = "DSK-8/1"
	note(c.CreateTicket(ctx, in))
	f.Status(opCreate, 400, 1)
	in.Reference = "DSK-9/1"
	note(c.CreateTicket(ctx, in))
	if len(errs) != 2 {
		t.Fatalf("errors: %v", errs)
	}
	all := logs.String() + strings.Join(errs, "\n")
	for _, secret := range []string{"CANARY", "SECRET-BODY-MARKER", FakeAppToken, FakeUserToken, "fake-session-"} {
		if strings.Contains(all, secret) {
			t.Errorf("%q in the logs or errors:\n%s", secret, all)
		}
	}
	var line map[string]any
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if err := json.Unmarshal([]byte(l), &line); err != nil {
			t.Fatal(err)
		}
	}
}
