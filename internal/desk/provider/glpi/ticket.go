package glpi

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const (
	// pageSize is the number of search results asked for at once.
	pageSize = 50
	// maxPages bounds a search. Past it the search fails: concluding "no such
	// ticket" from a partial read would create a duplicate.
	maxPages = 20
	// maxTitle is the length of a ticket title, in characters.
	maxTitle = 255
)

// Search field numbers of the Ticket item type.
const (
	fieldTitle = "1"
	fieldID    = "2"
)

var referenceRule = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/#-]{0,63}$`)

// ErrInvalidRequest: the request cannot be sent as it is; nothing was.
var ErrInvalidRequest = errors.New("glpi: invalid request")

// NewTicket is what a ticket is made of.
type NewTicket struct {
	// Reference is trica's key for the hand-off, such as DSK-12/1. It is what
	// makes the creation idempotent: never reuse one for another request.
	Reference string
	// Title is the subject, without the reference.
	Title string
	// Body is plain text; markup in it is shown, not interpreted.
	Body string
	// Category overrides Config.Category when not zero.
	Category int
}

// Created is the outcome of CreateTicket.
type Created struct {
	// ID is the ticket's number on the instance.
	ID int
	// Existing: a ticket with this reference was already there; nothing was
	// created.
	Existing bool
}

// Ticket is what is read back of a ticket.
type Ticket struct {
	ID int
	// Code is the instance's status number, 0 when it gave none.
	Code  int
	State State
}

// CreateTicket returns the ticket that carries in.Reference, creating it when
// the instance has none. After an error the caller may call again with the
// same reference: a ticket created by the failed attempt is found.
//
// The guarantee holds for one Client at a time per instance (the desk runs one
// sender), and for an instance that has finished the earlier attempt: leave at
// least Config.Timeout before trying again after ErrUnreachable.
func (c *Client) CreateTicket(ctx context.Context, in NewTicket) (Created, error) {
	if !referenceRule.MatchString(in.Reference) {
		return Created{}, invalid("reference must be 1 to 64 letters, digits or . _ / # -")
	}
	if in.Category < 0 {
		return Created{}, invalid("category cannot be negative")
	}
	title := title(in.Reference, in.Title)
	if title == tag(in.Reference) {
		return Created{}, invalid("title is empty")
	}
	select {
	case c.creating <- struct{}{}:
		defer func() { <-c.creating }()
	case <-ctx.Done():
		return Created{}, &Error{Op: opCreate, kind: ErrUnreachable, cause: ctx.Err()}
	}

	id, found, err := c.FindByReference(ctx, in.Reference)
	if err != nil {
		return Created{}, err
	}
	if found {
		c.log.InfoContext(ctx, "glpi ticket already there", "reference", in.Reference, "ticket", id)
		return Created{ID: id, Existing: true}, nil
	}

	input := map[string]any{"name": title, "content": content(in.Body)}
	category := c.category
	if in.Category != 0 {
		category = in.Category
	}
	if category != 0 {
		input["itilcategories_id"] = category
	}
	if c.entity != nil {
		input["entities_id"] = *c.entity
	}
	payload, err := json.Marshal(map[string]any{"input": input})
	if err != nil {
		return Created{}, invalid("cannot be encoded")
	}
	status, _, body, err := c.call(ctx, opCreate, http.MethodPost, "Ticket", nil, payload)
	if err != nil {
		return Created{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Created{}, answerError(opCreate, status, body)
	}
	var out struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(body, &out) != nil {
		return Created{}, &Error{Op: opCreate, Status: status, kind: ErrUnreadable}
	}
	id, ok := number(out.ID)
	if !ok || id <= 0 {
		return Created{}, &Error{Op: opCreate, Status: status, kind: ErrUnreadable}
	}
	c.log.InfoContext(ctx, "glpi ticket created", "reference", in.Reference, "ticket", id,
		"title_bytes", len(title), "body_bytes", len(in.Body))
	return Created{ID: id}, nil
}

// FindByReference looks for the ticket whose title carries reference. When
// several do, the oldest (lowest number) is returned. Tickets in the
// instance's bin, and tickets the account cannot see, are not found.
func (c *Client) FindByReference(ctx context.Context, reference string) (id int, found bool, err error) {
	if !referenceRule.MatchString(reference) {
		return 0, false, invalid("reference must be 1 to 64 letters, digits or . _ / # -")
	}
	want := strings.ToLower(tag(reference))
	matches, start := 0, 0
	for page := 0; ; page++ {
		if page == maxPages {
			return 0, false, &Error{Op: opSearch, kind: ErrUnreadable, cause: errors.New("too many results")}
		}
		q := url.Values{
			"criteria[0][field]":      {fieldTitle},
			"criteria[0][searchtype]": {"contains"},
			"criteria[0][value]":      {tag(reference)},
			"forcedisplay[0]":         {fieldTitle},
			"forcedisplay[1]":         {fieldID},
			"range":                   {strconv.Itoa(start) + "-" + strconv.Itoa(start+pageSize-1)},
		}
		status, _, body, err := c.call(ctx, opSearch, http.MethodGet, "search/Ticket", q, nil)
		if err != nil {
			return 0, false, err
		}
		// 206 is a partial result: there are more pages.
		if status != http.StatusOK && status != http.StatusPartialContent {
			return 0, false, answerError(opSearch, status, body)
		}
		var out struct {
			Total *int                         `json:"totalcount"`
			Data  []map[string]json.RawMessage `json:"data"`
		}
		unreadable := &Error{Op: opSearch, Status: status, kind: ErrUnreadable}
		if json.Unmarshal(body, &out) != nil || out.Total == nil {
			return 0, false, unreadable
		}
		for _, row := range out.Data {
			var name string
			n, ok := number(row[fieldID])
			if !ok || n <= 0 || json.Unmarshal(row[fieldTitle], &name) != nil {
				return 0, false, unreadable
			}
			// The instance matches loosely (_ is a wildcard there): check.
			if strings.Contains(strings.ToLower(name), want) {
				matches++
				if id == 0 || n < id {
					id = n
				}
			}
		}
		start += len(out.Data)
		if start >= *out.Total {
			break
		}
		if len(out.Data) == 0 {
			return 0, false, unreadable
		}
	}
	if matches > 1 {
		c.log.WarnContext(ctx, "glpi holds several tickets for one reference", "reference", reference, "tickets", matches, "kept", id)
	}
	return id, id != 0, nil
}

// GetTicket reads where a ticket stands. A status this package does not know
// gives StateUnknown, not an error.
func (c *Client) GetTicket(ctx context.Context, id int) (Ticket, error) {
	if id <= 0 {
		return Ticket{}, invalid("ticket number must be positive")
	}
	status, _, body, err := c.call(ctx, opGet, http.MethodGet, "Ticket/"+strconv.Itoa(id), nil, nil)
	if err != nil {
		return Ticket{}, err
	}
	if status != http.StatusOK {
		return Ticket{}, answerError(opGet, status, body)
	}
	var out struct {
		ID     json.RawMessage `json:"id"`
		Status json.RawMessage `json:"status"`
	}
	unreadable := &Error{Op: opGet, Status: status, kind: ErrUnreadable}
	if json.Unmarshal(body, &out) != nil {
		return Ticket{}, unreadable
	}
	if got, ok := number(out.ID); !ok || got != id {
		return Ticket{}, unreadable
	}
	code, ok := number(out.Status)
	if !ok {
		code = 0
	}
	return Ticket{ID: id, Code: code, State: StateOf(code)}, nil
}

func invalid(why string) error { return errors.Join(ErrInvalidRequest, errors.New(why)) }

// tag is how a reference is written in a title.
func tag(reference string) string { return "[" + reference + "]" }

// title puts the reference first, so that cutting a long title keeps it. The
// subject loses its square brackets: it must not pass for another reference.
func title(reference, subject string) string {
	subject = strings.Map(func(r rune) rune {
		switch {
		case r == '[':
			return '('
		case r == ']':
			return ')'
		case unicode.IsControl(r) || unicode.IsSpace(r):
			return ' '
		}
		return r
	}, subject)
	t := []rune(strings.TrimSpace(tag(reference) + " " + strings.Join(strings.Fields(subject), " ")))
	if len(t) > maxTitle {
		t = t[:maxTitle]
	}
	return string(t)
}

// content turns plain text into the HTML a ticket's description is.
func content(body string) string {
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	return strings.ReplaceAll(html.EscapeString(body), "\n", "<br>")
}
