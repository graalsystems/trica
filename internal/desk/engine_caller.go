package desk

// Who calls the desk: a person, known by their verified address, or a software agent, an
// API token of the desk scope known by the source it is bound to. An agent is a member of
// the groups that list its source, and never of an approval or fallback group. What only a
// person does (file, decide, send to a provider, cancel, work a task) refuses it.

import (
	"cmp"
	"context"

	"github.com/graalsystems/trica/internal/store"
)

// Kinds of a member of a group, as desk_group_members holds them.
const (
	memberPerson = "person"
	memberSource = "source"
)

// caller is a principal as the desk's groups name it.
type caller struct {
	kind   string // memberPerson or memberSource
	// member is the address, or the source. A person whose address is held by another account
	// has none here: they read what they filed under their subject, and no more.
	member  string
	subject string
	// admin says a desk administrator, who sees every ticket. An agent is never one.
	admin bool
}

// callerOf binds the address of a person to their account (ADR 0081), whichever door they
// come through.
func (s *Store) callerOf(ctx context.Context, by Viewer) (caller, error) {
	if by.Principal.DeskAgent() && by.Principal.Source != "" {
		return caller{kind: memberSource, member: by.Principal.Source, subject: by.Principal.Subject}, nil
	}
	email, subject, err := s.reader(ctx, by.Principal)
	if err != nil {
		return caller{}, err
	}
	return caller{kind: memberPerson, member: email, subject: subject, admin: by.DeskAdmin}, nil
}

// agentTypes are the types whose tickets software agents may see.
func (b *Bundle) agentTypes() []string {
	out := []string{}
	for i := range b.Types {
		if b.Types[i].AgentMode() != AgentsNone {
			out = append(out, b.Types[i].Key)
		}
	}
	return out
}

// sight is the visibility predicate of a caller over desk_tickets as t, with its three first
// parameters. An agent sees a ticket when the definitions in force let agents work its type
// and its source is in the group that handles it, a group of one of its tasks or a group
// that watches its type.
func (c caller) sight(d *Definitions) (string, []any) {
	if c.kind == memberSource {
		return visibleToAgent, []any{c.member, d.Bundle.agentTypes(), c.subject}
	}
	return visibleTo, []any{c.member, c.admin, c.subject}
}

// $3 is the subject, which gives an agent nothing.
const visibleToAgent = `($3::text IS NOT NULL AND t.type_key = ANY($2::text[])
	AND EXISTS (SELECT 1 FROM desk_group_members m WHERE m.kind = 'source' AND m.member = $1 AND m.group_name IN (
		SELECT k.group_name FROM desk_tasks k WHERE k.ticket_id = t.id
		UNION ALL SELECT t.group_name
		UNION ALL SELECT w.group_name FROM desk_type_watchers w WHERE w.type_key = t.type_key)))`

// Visible returns a ticket, by identifier or key, that the caller may see, a person or an
// agent; store.ErrNotFound for any other, whether it exists or not.
func (e *Engine) Visible(ctx context.Context, ref string, by Viewer) (*Ticket, error) {
	c, err := e.Store.callerOf(ctx, by)
	if err != nil {
		return nil, err
	}
	d, err := e.inForce(ctx, e.Store.DB.Pool)
	if err != nil || (d == nil && c.kind == memberSource) {
		return nil, cmp.Or(err, store.ErrNotFound)
	}
	return visible(ctx, e.Store.DB.Pool, d, c, ref)
}

func visible(ctx context.Context, q querier, d *Definitions, c caller, ref string) (*Ticket, error) {
	column := "t.key"
	if uuidPattern.MatchString(ref) {
		column = "t.id"
	} else if !keyOfTicket.MatchString(ref) {
		return nil, store.ErrNotFound
	}
	sight, args := c.sight(d)
	return scanTicket(q.QueryRow(ctx, `SELECT `+ticketCols+` FROM desk_tickets t WHERE `+column+` = $4 AND `+sight,
		append(args, ref)...))
}
