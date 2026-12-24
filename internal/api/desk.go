package api

import (
	"context"
	"time"
)

// Desk is the service desk (ADR 0074), as the REST API serves it. The implementation is
// internal/desk behind an adapter, so that this package owns its own types and errors
// (ADR 0025). Every method refuses with a *DeskError; a ticket the caller may not see is
// not found.
type Desk interface {
	// Types is the catalogue of the caller: the request types they may file.
	Types(ctx context.Context, by DeskCaller) (DeskCatalogue, error)
	Type(ctx context.Context, by DeskCaller, key string) (DeskType, error)
	// Preview says what filing would do and writes nothing.
	Preview(ctx context.Context, by DeskCaller, in DeskFiling) (DeskPreview, error)
	// File files a ticket; created is false when the idempotency key was already used
	// for the same filing.
	File(ctx context.Context, by DeskCaller, in DeskFiling) (t DeskTicket, created bool, err error)
	Tickets(ctx context.Context, by DeskCaller, q DeskTicketQuery) (items []DeskTicketSummary, total int, err error)
	// Ticket takes the identifier of a ticket or its key.
	Ticket(ctx context.Context, by DeskCaller, ref string) (DeskTicket, error)
	Comment(ctx context.Context, by DeskCaller, ref string, in DeskCommentInput) (c DeskComment, created bool, err error)
	// Approvals are the approval lines the caller may decide now.
	Approvals(ctx context.Context, by DeskCaller) ([]DeskWaiting, error)
	Decide(ctx context.Context, by DeskCaller, ref, approval string, in DeskDecision) (DeskTicket, error)
	Cancel(ctx context.Context, by DeskCaller, ref string) (DeskTicket, error)
	// Membership is what GET /me says of the desk, nil when the caller has no identity
	// the desk knows.
	Membership(ctx context.Context, by DeskCaller) (*DeskMembership, error)
}

// DeskCaller is who asks. Admin says the Authorizer gives them desk.admin.
type DeskCaller struct {
	Principal Principal
	Admin     bool
}

// DeskError is a refusal of the desk: the status and the problem slug it is answered with.
type DeskError struct {
	Status int
	Slug   string
	Detail string
	// Fields says what is wrong with each answer of a form.
	Fields []ProblemField
}

func (e *DeskError) Error() string { return "api: desk: " + e.Slug + ": " + e.Detail }

// DeskText is a label in several languages, keyed by language code.
type DeskText map[string]string

// DeskMembership is what the desk knows the caller is part of.
type DeskMembership struct {
	// Groups are the groups of the definitions in force the caller is in.
	Groups []string `json:"groups"`
}

// DeskCatalogue lists the request types the caller may file.
type DeskCatalogue struct {
	// Revision is that of the definitions in force; 0 when none ever were.
	Revision int           `json:"revision"`
	Types    []DeskTypeRef `json:"types"`
}

// DeskTypeRef is one request type in the catalogue.
type DeskTypeRef struct {
	Key         string   `json:"key"`
	Kind        string   `json:"kind"`
	Title       DeskText `json:"title"`
	Description DeskText `json:"description"`
	// MayFile says the caller may file it for themself, MayFileForOthers for somebody
	// else.
	MayFile          bool `json:"may_file"`
	MayFileForOthers bool `json:"may_file_for_others"`
}

// DeskType is one request type with its form.
type DeskType struct {
	DeskTypeRef
	Revision int         `json:"revision"`
	Fields   []DeskField `json:"fields"`
	// AmountFrom names the field the amount of a request is read from.
	AmountFrom string `json:"amount_from,omitempty"`
}

// DeskField is one question of a form.
type DeskField struct {
	Key      string   `json:"key"`
	Kind     string   `json:"kind"`
	Label    DeskText `json:"label"`
	Help     DeskText `json:"help"`
	Required bool     `json:"required"`
	// Choices are the values a choice or multi_choice field takes.
	Choices []DeskChoice `json:"choices"`
	// ShareWithProvider says the answer is part of what is handed to a provider.
	ShareWithProvider bool   `json:"share_with_provider"`
	MaxLength         int    `json:"max_length,omitempty"`
	Currency          string `json:"currency,omitempty"`
}

// DeskChoice is one value of a choice field. A price is in cents, without tax.
type DeskChoice struct {
	Key        string   `json:"key"`
	Label      DeskText `json:"label"`
	PriceCents *int64   `json:"price_cents,omitempty"`
	Currency   string   `json:"currency,omitempty"`
}

// DeskFiling is a request as somebody makes it.
type DeskFiling struct {
	Type string `json:"type"`
	// Answers are the answers of the form by field key.
	Answers map[string]any `json:"answers"`
	// For is the person the request is for, when it is not the caller.
	For *DeskBeneficiary `json:"for,omitempty"`
	// IdempotencyKey makes a repeated filing by the same caller return the first ticket.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// DeskBeneficiary is a colleague by address, or a future colleague who has none yet: a
// name, an arrival date and an entity.
type DeskBeneficiary struct {
	Email       string `json:"email,omitempty"`
	Name        string `json:"name,omitempty"`
	ArrivalDate string `json:"arrival_date,omitempty"`
	Entity      string `json:"entity,omitempty"`
}

// DeskPreview is what filing would do.
type DeskPreview struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	Revision    int    `json:"revision"`
	State       string `json:"state"`
	AmountCents *int64 `json:"amount_cents,omitempty"`
	Currency    string `json:"currency,omitempty"`
	// Approvals are the lines the answers open, by stage.
	Approvals []DeskPlanLine `json:"approvals"`
}

// DeskPlanLine is one line of an approval plan that is not filed yet. Lines of one stage
// run side by side, a higher stage runs after.
type DeskPlanLine struct {
	Stage int    `json:"stage"`
	Group string `json:"group"`
	// Holder is the group that would decide; empty when nobody may, which blocked says.
	Holder  string `json:"holder,omitempty"`
	Blocked bool   `json:"blocked"`
}

// DeskTicketQuery narrows a list of tickets.
type DeskTicketQuery struct {
	Mine   bool
	State  string
	Limit  int
	Offset int
}

// DeskTicketSummary is a ticket in a list.
type DeskTicketSummary struct {
	ID             string    `json:"id"`
	Key            string    `json:"key"`
	Kind           string    `json:"kind"`
	Type           string    `json:"type"`
	Title          string    `json:"title"`
	State          string    `json:"state"`
	RequesterEmail string    `json:"requester_email,omitempty"`
	RequesterName  string    `json:"requester_name,omitempty"`
	AmountCents    *int64    `json:"amount_cents,omitempty"`
	Currency       string    `json:"currency,omitempty"`
	Version        int       `json:"version"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// DeskTicket is one ticket with everything the caller may see of it.
type DeskTicket struct {
	DeskTicketSummary
	FiledByEmail string         `json:"filed_by_email,omitempty"`
	FiledVia     string         `json:"filed_via"`
	Arrival      *DeskArrival   `json:"arrival,omitempty"`
	Answers      []DeskAnswer   `json:"answers"`
	Approvals    []DeskApproval `json:"approvals"`
	Tasks        []DeskTask     `json:"tasks"`
	// Comments holds the internal notes for who works the ticket only.
	Comments []DeskComment `json:"comments"`
	// Duplicates are other tickets for the same catalogue item and the same person, told
	// to who may approve this one.
	Duplicates []DeskDuplicate `json:"duplicates"`
	// Allowed are the actions the caller may take now, blocked those they may not, with
	// the reason as a code.
	Allowed []string      `json:"allowed"`
	Blocked []DeskBlocked `json:"blocked"`
}

// DeskArrival describes a beneficiary who is a future colleague.
type DeskArrival struct {
	Date   string `json:"date"`
	Entity string `json:"entity"`
}

// DeskAnswer is one answer of the form, with the labels of the revision the ticket was
// filed under.
type DeskAnswer struct {
	Field string   `json:"field"`
	Kind  string   `json:"kind"`
	Label DeskText `json:"label"`
	Value any      `json:"value"`
	// Choices are the chosen values of a choice field, in words.
	Choices  []DeskChoice `json:"choices"`
	Currency string       `json:"currency,omitempty"`
}

// DeskApproval is one approval line of a ticket.
type DeskApproval struct {
	ID     string `json:"id"`
	Stage  int    `json:"stage"`
	Group  string `json:"group"`
	State  string `json:"state"`
	Holder string `json:"holder,omitempty"`
	// Blocked says nobody is left to decide the line.
	Blocked        bool       `json:"blocked"`
	RequestedAt    *time.Time `json:"requested_at,omitempty"`
	DueAt          *time.Time `json:"due_at,omitempty"`
	DecidedAt      *time.Time `json:"decided_at,omitempty"`
	DecidedByEmail string     `json:"decided_by_email,omitempty"`
	DecidedByName  string     `json:"decided_by_name,omitempty"`
	Comment        string     `json:"comment,omitempty"`
	// MayDecide says the caller is who may decide the line now.
	MayDecide bool `json:"may_decide"`
}

// DeskTask is one piece of work of a ticket.
type DeskTask struct {
	ID          string     `json:"id"`
	Key         string     `json:"key"`
	Label       DeskText   `json:"label"`
	Kind        string     `json:"kind"`
	Group       string     `json:"group"`
	Provider    string     `json:"provider,omitempty"`
	State       string     `json:"state"`
	ExternalRef string     `json:"external_ref,omitempty"`
	ExternalURL string     `json:"external_url,omitempty"`
	HandoffText string     `json:"handoff_text,omitempty"`
	ResultNote  string     `json:"result_note,omitempty"`
	OpenedAt    *time.Time `json:"opened_at,omitempty"`
	HandedAt    *time.Time `json:"handed_at,omitempty"`
	DoneAt      *time.Time `json:"done_at,omitempty"`
}

// DeskComment is one comment of a ticket.
type DeskComment struct {
	ID          string    `json:"id"`
	Visibility  string    `json:"visibility"`
	Purpose     string    `json:"purpose"`
	AuthorKind  string    `json:"author_kind"`
	AuthorEmail string    `json:"author_email,omitempty"`
	AuthorName  string    `json:"author_name,omitempty"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
}

// DeskCommentInput is what a person writes.
type DeskCommentInput struct {
	Body string `json:"body"`
	// Visibility is public (the default) or internal, a note for who works the ticket.
	Visibility     string `json:"visibility,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// DeskDuplicate is another ticket that asks for the same thing for the same person.
type DeskDuplicate struct {
	Key       string    `json:"key"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

// DeskBlocked is an action the caller may not take now.
type DeskBlocked struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// DeskWaiting is one approval line that waits for the caller.
type DeskWaiting struct {
	Ticket     DeskTicketSummary `json:"ticket"`
	Approval   DeskApproval      `json:"approval"`
	Duplicates []DeskDuplicate   `json:"duplicates"`
}

// DeskInbox lists what waits for the caller's decision, oldest ticket first.
type DeskInbox struct {
	Items []DeskWaiting `json:"items"`
}

// DeskDecision is what a person decides on an approval line. A rejection needs a reason.
type DeskDecision struct {
	// Verdict is approve or reject.
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
}
