package desk

// What the desk tells the clients of its MCP endpoint (ADR 0083): a person as on the REST
// API, and a software agent as far as its groups and the type's agent mode go.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// CallerInfo is a caller as the desk knows them.
type CallerInfo struct {
	// Agent says a token of the desk scope; Source is then set and Email empty.
	Agent  bool
	Email  string
	Source string
	// Groups are those of the definitions in force the caller is in, sorted.
	Groups []string
	// Revision is that of the definitions in force, 0 while none ever was.
	Revision int
}

// inForce is the definitions in force, nil while none ever was.
func (e *Engine) inForce(ctx context.Context, q querier) (*Definitions, error) {
	d, err := e.definitions(ctx, q)
	if errors.Is(err, ErrNoDefinitions) {
		return nil, nil
	}
	return d, err
}

// Identify says who by is to the desk.
func (e *Engine) Identify(ctx context.Context, by Viewer) (*CallerInfo, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return nil, err
	}
	d, err := e.inForce(ctx, e.Store.DB.Pool)
	if err != nil {
		return nil, err
	}
	out := &CallerInfo{Agent: c.kind == memberSource}
	if out.Agent {
		out.Source = c.member
	} else {
		out.Email = c.member
	}
	if d != nil {
		out.Revision = d.Revision
	}
	rows, err := e.Store.DB.Pool.Query(ctx, `SELECT group_name FROM desk_group_members
		WHERE kind = $1 AND member = $2 ORDER BY group_name COLLATE "C"`, c.kind, c.member)
	if err != nil {
		return nil, err
	}
	out.Groups, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return out, err
}

// Types returns the request types a caller is offered, with the revision in force: for a
// person those of Catalogue, for an agent those software agents may work, of which it may
// file none.
func (e *Engine) Types(ctx context.Context, by Viewer) (int, []Offered, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return 0, nil, err
	}
	if c.kind == memberPerson {
		return e.Catalogue(ctx, by.Principal)
	}
	d, err := e.inForce(ctx, e.Store.DB.Pool)
	if err != nil || d == nil {
		return 0, []Offered{}, err
	}
	out := []Offered{}
	for i := range d.Bundle.Types {
		if t := &d.Bundle.Types[i]; t.AgentMode() != AgentsNone {
			// No address is that of an agent: what is computed for one does not matter.
			o := d.Bundle.offered(t, "")
			o.MayFile, o.MayFileForOthers = false, false
			out = append(out, o)
		}
	}
	return d.Revision, out, nil
}

// SearchFilter narrows a search of tickets.
type SearchFilter struct {
	TicketFilter
	// Type, when set, keeps the tickets of one request type.
	Type string
	// Query, when set, keeps the tickets whose key or title contains it, whatever the case.
	Query string
}

// Search returns a page of the tickets a caller may see, newest first, with how many there
// are in all.
func (e *Engine) Search(ctx context.Context, by Viewer, f SearchFilter, limit, offset int) ([]Ticket, int, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return nil, 0, err
	}
	if f.State != "" && !slices.Contains(ticketStates, f.State) {
		return nil, 0, &InvalidForm{Errors: []FieldError{{Field: "state", Message: "is not a state of a ticket"}}}
	}
	d, err := e.inForce(ctx, e.Store.DB.Pool)
	if err != nil || (d == nil && c.kind == memberSource) {
		return []Ticket{}, 0, err
	}
	sight, args := c.sight(d)
	mine := f.Mine && c.kind == memberPerson
	if f.Mine && !mine {
		return []Ticket{}, 0, nil
	}
	pattern := ""
	if f.Query != "" {
		pattern = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
	}
	// $1 to $3 are the predicate's. An agent asks for nothing of its own, so $1 is only
	// read as an address when mine holds.
	where := ` FROM desk_tickets t WHERE ` + sight + `
		AND (NOT $4::boolean OR t.requester_email = $1::text OR t.filed_by_email = $1::text)
		AND ($5 = '' OR t.state = $5)
		AND ($6 = '' OR t.type_key = $6)
		AND ($7 = '' OR t.key ILIKE $7 OR t.title ILIKE $7)`
	args = append(args, mine, f.State, f.Type, pattern)
	var total int
	if err := e.Store.DB.Pool.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := e.Store.DB.Pool.Query(ctx, `SELECT `+ticketCols+where+`
		ORDER BY t.created_at DESC, t.key DESC LIMIT $8 OFFSET $9`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	got, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Ticket, error) {
		t, err := scanTicket(row)
		if err != nil {
			return Ticket{}, err
		}
		return *t, nil
	})
	return got, total, err
}
