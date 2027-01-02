package mcp

// What the desk tools ask of the desk, and how its answers and refusals are worded. The
// interface is deliberately narrow (ADR 0083): it has no way to decide, send, cancel,
// close, reopen, erase or administer, so no tool can.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/graalsystems/trica/internal/api"
	"github.com/graalsystems/trica/internal/auth"
	"github.com/graalsystems/trica/internal/desk"
	"github.com/graalsystems/trica/internal/store"
)

// Desk is the service desk as its MCP endpoint uses it; *desk.Engine implements it. File
// is a person's and Note writes an internal note: the engine refuses both to anybody else.
type Desk interface {
	Identify(ctx context.Context, by desk.Viewer) (*desk.CallerInfo, error)
	Types(ctx context.Context, by desk.Viewer) (int, []desk.Offered, error)
	Search(ctx context.Context, by desk.Viewer, f desk.SearchFilter, limit, offset int) ([]desk.Ticket, int, error)
	View(ctx context.Context, ref string, by desk.Viewer) (*desk.Details, error)
	Plan(ctx context.Context, s desk.Submission, p *auth.Principal) (*desk.Preview, [][]string, error)
	File(ctx context.Context, s desk.Submission, p *auth.Principal) (*desk.Ticket, bool, error)
	Note(ctx context.Context, ref string, n desk.NewNote, by desk.Viewer) (*desk.Comment, bool, error)
	// Options lists the devices of an object field, by the function the REST API uses.
	Options(ctx context.Context, p *auth.Principal, typeKey, field, forEmail, text string) ([]desk.Device, error)
}

// maxDeskAnswer bounds the JSON of an answer of a desk tool.
const maxDeskAnswer = 48 << 10

// maxDeskText is how many characters of one free text an answer holds at most.
const maxDeskText = 4000

// deskViewer is the caller of a tool as the desk knows them.
func (t *tc) deskViewer() (desk.Viewer, error) {
	p, ok := t.p.Credential.(*auth.Principal)
	if !ok || p == nil {
		return desk.Viewer{}, desk.ErrHumanOnly
	}
	return desk.Viewer{Principal: p, DeskAdmin: t.s.auth.Allow(t.p, actionDeskAdmin, "", "")}, nil
}

// deskRefusals are the errors of the desk that are the caller's; the slug of each is the
// text of its error.
var deskRefusals = []struct {
	err    error
	status int
	detail string
}{
	{desk.ErrHumanOnly, http.StatusForbidden, "only a person may do this"},
	{desk.ErrIdentityIncomplete, http.StatusForbidden, "your token carries no verified e-mail address, which is how the desk knows you"},
	{desk.ErrNotAllowed, http.StatusForbidden, "you may not do this"},
	{desk.ErrStaleVersion, http.StatusConflict, "the ticket changed; read it again"},
	{desk.ErrTransition, http.StatusConflict, "the ticket does not allow this now"},
	{desk.ErrNoDefinitions, http.StatusConflict, "no definitions are in force"},
	{desk.ErrNoApprovalRoute, http.StatusUnprocessableEntity, "no approval line applies to these answers"},
	{desk.ErrUnknownType, http.StatusUnprocessableEntity, "there is no such request type"},
	{desk.ErrUnknownField, http.StatusNotFound, "the type has no such object field"},
}

// deskFailed words an error of the desk. Others are passed on: dispatch knows "not found"
// and answers the rest as its own failure, without their text.
func deskFailed(err error) error {
	var bad *desk.InvalidForm
	switch {
	case err == nil:
		return nil
	case errors.As(err, &bad):
		// The messages name fields and never quote an answer.
		said := make([]string, len(bad.Errors))
		for i, f := range bad.Errors {
			said[i] = f.Field + " " + f.Message
		}
		return &deskFailure{http.StatusUnprocessableEntity, "invalid-form", strings.Join(said, "; ")}
	case errors.Is(err, desk.ErrIdempotencyReuse):
		return &deskFailure{http.StatusConflict, "idempotency-reuse", "this action_key was already used for something else"}
	case errors.Is(err, store.ErrNotFound):
		return &deskFailure{http.StatusNotFound, "not-found", "there is no such thing, or you may not see it"}
	}
	for _, r := range deskRefusals {
		if !errors.Is(err, r.err) {
			continue
		}
		detail := r.detail
		if _, more, ok := strings.Cut(err.Error(), r.err.Error()+": "); ok {
			detail = more
		}
		return &deskFailure{r.status, r.err.Error(), detail}
	}
	return err
}

// untrusted wraps a free text somebody wrote, cut to limit characters; nil for none.
func untrusted(text, author string, limit int) *Untrusted {
	if text == "" {
		return nil
	}
	u := &Untrusted{Untrusted: true, Text: text, AuthorKind: author}
	if utf8.RuneCountInString(text) > limit {
		u.Text, u.Truncated = string([]rune(text)[:limit]), true
	}
	return u
}

// fits says whether an answer is small enough to be sent.
func fits(v any) bool {
	raw, err := json.Marshal(v)
	return err == nil && len(raw) <= maxDeskAnswer
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Who wrote a text, as an answer says it.
const (
	authorUser   = "user"
	authorAgent  = "agent"
	authorSystem = "system"
)

func authorKind(stored string) string {
	if stored == string(api.KindToken) {
		return authorAgent
	}
	return stored
}
