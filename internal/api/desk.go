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

	// Upload keeps a file as a pending upload of the caller. What it is, is decided from
	// its content (ADR 0088).
	Upload(ctx context.Context, by DeskCaller, name string, content []byte) (DeskAttachment, error)
	// Attach makes pending uploads of the caller the attachments of a ticket they see.
	Attach(ctx context.Context, by DeskCaller, ref string, in DeskAttach) (DeskTicket, error)
	// Download returns an attachment to somebody who sees its ticket; anybody else, and
	// an unknown one, is told "not found" the same way.
	Download(ctx context.Context, by DeskCaller, ref, attachment string) (DeskFile, error)
	// Membership is what GET /me says of the desk, nil when the caller has no identity
	// the desk knows.
	Membership(ctx context.Context, by DeskCaller) (*DeskMembership, error)

	// Work is the unfinished tasks of the caller's groups.
	Work(ctx context.Context, by DeskCaller) ([]DeskWork, error)
	// Handoff is the exact text sending an external task would hand over.
	Handoff(ctx context.Context, by DeskCaller, ref, task string) (DeskHandoff, error)
	Send(ctx context.Context, by DeskCaller, ref, task string, in DeskSend) (DeskTicket, error)
	SetReference(ctx context.Context, by DeskCaller, ref, task string, in DeskReference) (DeskTicket, error)
	Complete(ctx context.Context, by DeskCaller, ref, task string, in DeskCompletion) (DeskTicket, error)
	Reopen(ctx context.Context, by DeskCaller, ref string, in DeskTurn) (DeskTicket, error)
	Resolve(ctx context.Context, by DeskCaller, ref string, in DeskTurn) (DeskTicket, error)

	// Definitions says what is in force and what the directory holds.
	Definitions(ctx context.Context, by DeskCaller) (DeskDefinitions, error)
	// Reload activates the definitions of the directory.
	Reload(ctx context.Context, by DeskCaller) (DeskReload, error)
	Reassign(ctx context.Context, by DeskCaller, ref, approval string, in DeskReassignment) (DeskTicket, error)
	// Identities are the bindings in conflict, or set aside by a confirmation.
	Identities(ctx context.Context, by DeskCaller) ([]DeskIdentity, error)
	ConfirmIdentity(ctx context.Context, by DeskCaller, in DeskIdentityConfirmation) error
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
	// RetryAfter, when positive, is the delay in seconds before the caller may try again.
	RetryAfter int
}

func (e *DeskError) Error() string { return "api: desk: " + e.Slug + ": " + e.Detail }

// DeskText is a label in several languages, keyed by language code.
type DeskText map[string]string

// DeskMembership is what the desk knows the caller is part of.
type DeskMembership struct {
	// Groups are the groups of the definitions in force the caller is in.
	Groups []string `json:"groups"`
	// IdentityConflict says the caller's address is held by another account: they read
	// what they filed, and nothing more until a desk administrator confirms them.
	IdentityConflict bool `json:"identity_conflict,omitempty"`
}

// DeskCatalogue lists the request types the caller may file.
type DeskCatalogue struct {
	// Revision is that of the definitions in force; 0 when none ever were.
	Revision int           `json:"revision"`
	Types    []DeskTypeRef `json:"types"`
	// Categories are all the declared ones, in display order, whatever the caller may file.
	Categories []DeskCategory `json:"categories"`
}

// DeskCategory is a titled group of request types. Icon is a name from the closed list the
// UI ships.
type DeskCategory struct {
	Key         string   `json:"key"`
	Title       DeskText `json:"title"`
	Description DeskText `json:"description"`
	Icon        string   `json:"icon"`
}

// DeskKeywords are search words by language.
type DeskKeywords map[string][]string

// DeskTypeRef is one request type in the catalogue.
type DeskTypeRef struct {
	Key         string   `json:"key"`
	Kind        string   `json:"kind"`
	Title       DeskText `json:"title"`
	Description DeskText `json:"description"`
	// Category is the key of the category the type is under, empty for none.
	Category string       `json:"category,omitempty"`
	Keywords DeskKeywords `json:"keywords"`
	// General marks the type to propose when a search finds nothing.
	General bool `json:"general"`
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
	// MinFiles and MaxFiles are the counts of a file field: the fewest it takes whatever
	// the answers (more may be asked, the server says so) and the most, 1 when the
	// definition says none.
	MinFiles int `json:"min_files,omitempty"`
	MaxFiles int `json:"max_files,omitempty"`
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
	Type  string `json:"type"`
	Title string `json:"title"`
	// TitleText is title in each language of the definitions.
	TitleText   DeskText `json:"title_text,omitempty"`
	Revision    int      `json:"revision"`
	State       string   `json:"state"`
	AmountCents *int64   `json:"amount_cents,omitempty"`
	Currency    string   `json:"currency,omitempty"`
	// Approvals are the lines the answers open, by stage.
	Approvals []DeskPlanLine `json:"approvals"`
}

// DeskPlanLine is one line of an approval plan that is not filed yet. Lines of one stage
// run side by side, a higher stage runs after.
type DeskPlanLine struct {
	Stage int    `json:"stage"`
	Group string `json:"group"`
	// GroupLabel names the group for a reader, absent when the definitions do not.
	GroupLabel DeskText `json:"group_label,omitempty"`
	// Holder is the group that would decide; empty when nobody may, which blocked says.
	Holder      string   `json:"holder,omitempty"`
	HolderLabel DeskText `json:"holder_label,omitempty"`
	Blocked     bool     `json:"blocked"`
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
	ID    string `json:"id"`
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Type  string `json:"type"`
	Title string `json:"title"`
	// TitleText is title in each language of the revision the ticket was filed under,
	// absent when the ticket has no title left.
	TitleText      DeskText  `json:"title_text,omitempty"`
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
	// Attachments are the files of the ticket, in the order they were attached.
	Attachments []DeskAttachment `json:"attachments"`
	// ApprovalDigest names what a decision taken now would approve: the form and the
	// attachments. An approver sends it back as the digest of the decision.
	ApprovalDigest string `json:"approval_digest"`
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
	ID    string `json:"id"`
	Stage int    `json:"stage"`
	Group string `json:"group"`
	// GroupLabel names the group for a reader, absent when the definitions do not.
	GroupLabel  DeskText `json:"group_label,omitempty"`
	State       string   `json:"state"`
	Holder      string   `json:"holder,omitempty"`
	HolderLabel DeskText `json:"holder_label,omitempty"`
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
	ID    string   `json:"id"`
	Key   string   `json:"key"`
	Label DeskText `json:"label"`
	Kind  string   `json:"kind"`
	Group string   `json:"group"`
	// GroupLabel names the group for a reader, absent when the definitions do not.
	GroupLabel  DeskText   `json:"group_label,omitempty"`
	Provider    string     `json:"provider,omitempty"`
	State       string     `json:"state"`
	ExternalRef string     `json:"external_ref,omitempty"`
	ExternalURL string     `json:"external_url,omitempty"`
	HandoffText string     `json:"handoff_text,omitempty"`
	ResultNote  string     `json:"result_note,omitempty"`
	OpenedAt    *time.Time `json:"opened_at,omitempty"`
	HandedAt    *time.Time `json:"handed_at,omitempty"`
	DoneAt      *time.Time `json:"done_at,omitempty"`
	// Allowed are what the caller may do now on the task: complete, send, set_reference.
	Allowed []string `json:"allowed"`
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
	// Digest is the approval_digest of the ticket the person read. When it is not what
	// would be approved now, because a file was added since, the decision is refused (409)
	// and nothing is recorded. Without it the decision is taken on what there is.
	Digest string `json:"digest,omitempty"`
}

// DeskAttachment is a file of a ticket, or a pending upload, without its bytes. Its name is
// data written by somebody: show it as text.
type DeskAttachment struct {
	ID string `json:"id"`
	// Field is the file field it answers; empty when it was added to the ticket.
	Field string `json:"field,omitempty"`
	Name  string `json:"name"`
	// MediaType is what the content was found to be, not what the client said.
	MediaType   string    `json:"media_type"`
	Size        int       `json:"size"`
	SHA256      string    `json:"sha256"`
	AuthorEmail string    `json:"author_email,omitempty"`
	AuthorName  string    `json:"author_name,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	// AttachedAt is absent for a pending upload.
	AttachedAt *time.Time `json:"attached_at,omitempty"`
	// AddedAfterApproval says it was added to the ticket after the first decision of a
	// person on it: that decision did not see it.
	AddedAfterApproval bool `json:"added_after_approval"`
}

// DeskAttach is the list of pending uploads to attach to a ticket.
type DeskAttach struct {
	Uploads []string `json:"uploads"`
}

// DeskFile is an attachment with its bytes, for a download.
type DeskFile struct {
	Name string
	// Disposition is the Content-Disposition header that makes a browser save the file.
	Disposition string
	MediaType   string
	Size        int
	SHA256      string
	Content     []byte
}

// DeskWork is one unfinished task of the caller's groups.
type DeskWork struct {
	Ticket DeskTicketSummary `json:"ticket"`
	Task   DeskTask          `json:"task"`
}

// DeskQueue lists the work that waits for the caller's groups, oldest ticket first.
type DeskQueue struct {
	Items []DeskWork `json:"items"`
}

// DeskHandoff is what sending an external task would do.
type DeskHandoff struct {
	Provider string `json:"provider"`
	// Automatic says the desk delivers the request; otherwise the person pastes it at the
	// provider, then says it is sent.
	Automatic    bool   `json:"automatic"`
	NewTicketURL string `json:"new_ticket_url,omitempty"`
	// Reference, title and body are the exact text that leaves.
	Reference string `json:"reference"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	// Digest names this text: sending gives it back.
	Digest string `json:"digest"`
}

// DeskSend is the click of the person who read the text of a hand-off.
type DeskSend struct {
	Digest string `json:"digest"`
	// Reference is the provider's, when the person already has it.
	Reference string `json:"reference,omitempty"`
}

// DeskReference is the reference a provider gave.
type DeskReference struct {
	Reference string `json:"reference"`
}

// DeskCompletion records that a task is done.
type DeskCompletion struct {
	Note string `json:"note,omitempty"`
}

// DeskTurn reopens or resolves a ticket, with an optional public comment.
type DeskTurn struct {
	Comment string `json:"comment,omitempty"`
}

// DeskReassignment moves an approval line to another group. The reason is kept as an
// internal note.
type DeskReassignment struct {
	Group  string `json:"group"`
	Reason string `json:"reason"`
}

// DeskDefinitions is the state of the definitions of the desk.
type DeskDefinitions struct {
	// Active is what is in force, absent when nothing ever was.
	Active *DeskActiveDefinitions `json:"active,omitempty"`
	// Directory is what the definitions directory of this server holds now.
	Directory DeskDirectory `json:"directory"`
}

// DeskActiveDefinitions is the set of definitions in force.
type DeskActiveDefinitions struct {
	Revision    int             `json:"revision"`
	Digest      string          `json:"digest"`
	ActivatedAt time.Time       `json:"activated_at"`
	Types       []DeskTypeName  `json:"types"`
	Groups      []DeskGroupSize `json:"groups"`
}

// DeskTypeName names a request type.
type DeskTypeName struct {
	Key   string   `json:"key"`
	Kind  string   `json:"kind"`
	Title DeskText `json:"title"`
}

// DeskGroupSize counts the members of a group.
type DeskGroupSize struct {
	Name    string `json:"name"`
	People  int    `json:"people"`
	Sources int    `json:"sources"`
}

// DeskDirectory is what a reload would read.
type DeskDirectory struct {
	// State is in_force (the directory holds what is in force), pending (a reload would
	// activate it), refused (a reload would be refused) or unset (no directory).
	State    string `json:"state"`
	Revision int    `json:"revision,omitempty"`
	// Reason and detail say why a directory is refused: invalid, stale or conflict.
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// DeskReload is what a reload did.
type DeskReload struct {
	// Activated is false when the directory holds what is already in force.
	Activated        bool `json:"activated"`
	Revision         int  `json:"revision"`
	PreviousRevision int  `json:"previous_revision"`
	// GroupsChanged names the groups whose members changed.
	GroupsChanged []string `json:"groups_changed"`
}

// DeskIdentity is an address a subject presented while another one holds it.
type DeskIdentity struct {
	Subject   string    `json:"subject"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	// HeldBy is the subject that holds the address.
	HeldBy string `json:"held_by"`
}

// DeskIdentities lists the identity conflicts, newest first.
type DeskIdentities struct {
	Items []DeskIdentity `json:"items"`
}

// DeskIdentityConfirmation gives an address to a subject.
type DeskIdentityConfirmation struct {
	Subject string `json:"subject"`
	Email   string `json:"email"`
}
