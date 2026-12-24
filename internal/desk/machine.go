package desk

// The state machines of the desk (ADR 0074). They are pure and fixed: the same for every
// request type. They say which moves exist, never who may make one or when: that is the
// engine's, which makes no change of state they refuse.

import (
	"errors"
	"fmt"
)

// States of a ticket.
const (
	StateAwaitingApproval = "awaiting_approval"
	StateOpen             = "open"
	StateInProgress       = "in_progress"
	StateOnHold           = "on_hold"
	StateResolved         = "resolved"
	StateClosed           = "closed"
	StateRejected         = "rejected"
	StateCancelled        = "cancelled"
)

// States of an approval line.
const (
	ApprovalPending   = "pending"
	ApprovalRequested = "requested"
	ApprovalApproved  = "approved"
	ApprovalRejected  = "rejected"
	ApprovalCancelled = "cancelled"
)

// States of a task.
const (
	TaskPending         = "pending"
	TaskOpen            = "open"
	TaskWaitingExternal = "waiting_external"
	TaskDone            = "done"
	TaskCancelled       = "cancelled"
)

// Trigger is what moves a ticket, an approval line or a task.
type Trigger string

// Triggers of a ticket.
const (
	TicketApproved Trigger = "approved" // every approval line is approved
	TicketRejected Trigger = "rejected" // one approval line is rejected
	TicketCancel   Trigger = "cancel"
	TicketStart    Trigger = "start"
	TicketHold     Trigger = "hold"
	TicketResume   Trigger = "resume"
	TicketResolve  Trigger = "resolve"
	TicketReopen   Trigger = "reopen"
	TicketClose    Trigger = "close"
)

// Triggers of an approval line. There is none for a delay: time never approves.
const (
	LineRequest Trigger = "request" // its stage is reached
	LineApprove Trigger = "approve"
	LineReject  Trigger = "reject"
	LineCancel  Trigger = "cancel"
)

// Triggers of a task.
const (
	WorkOpen   Trigger = "open"
	WorkSend   Trigger = "send" // handed to a provider
	WorkDone   Trigger = "done"
	WorkCancel Trigger = "cancel"
)

// ErrTransition says a state machine has no such move.
var ErrTransition = errors.New("invalid-transition")

// machine lists, for every state, the triggers it takes and where each leads.
type machine map[string]map[Trigger]string

var ticketMachine = machine{
	StateAwaitingApproval: {TicketApproved: StateOpen, TicketRejected: StateRejected, TicketCancel: StateCancelled},
	StateOpen: {TicketStart: StateInProgress, TicketHold: StateOnHold, TicketResolve: StateResolved,
		TicketCancel: StateCancelled},
	StateInProgress: {TicketHold: StateOnHold, TicketResolve: StateResolved, TicketCancel: StateCancelled},
	StateOnHold:     {TicketResume: StateInProgress, TicketResolve: StateResolved, TicketCancel: StateCancelled},
	StateResolved:   {TicketReopen: StateInProgress, TicketClose: StateClosed},
	StateClosed:     {},
	StateRejected:   {},
	StateCancelled:  {},
}

var approvalMachine = machine{
	ApprovalPending:   {LineRequest: ApprovalRequested, LineCancel: ApprovalCancelled},
	ApprovalRequested: {LineApprove: ApprovalApproved, LineReject: ApprovalRejected, LineCancel: ApprovalCancelled},
	ApprovalApproved:  {},
	ApprovalRejected:  {},
	ApprovalCancelled: {},
}

var taskMachine = machine{
	TaskPending:         {WorkOpen: TaskOpen, WorkCancel: TaskCancelled},
	TaskOpen:            {WorkSend: TaskWaitingExternal, WorkDone: TaskDone, WorkCancel: TaskCancelled},
	TaskWaitingExternal: {WorkDone: TaskDone, WorkCancel: TaskCancelled},
	TaskDone:            {},
	TaskCancelled:       {},
}

func (m machine) next(what, state string, t Trigger) (string, error) {
	if to, ok := m[state][t]; ok {
		return to, nil
	}
	return "", fmt.Errorf("%w: a %s in state %q does not take %q", ErrTransition, what, state, t)
}

// NextTicketState is the state a trigger leads a ticket to, or ErrTransition.
func NextTicketState(state string, t Trigger) (string, error) {
	return ticketMachine.next("ticket", state, t)
}

// NextApprovalState is the state a trigger leads an approval line to, or ErrTransition.
func NextApprovalState(state string, t Trigger) (string, error) {
	return approvalMachine.next("approval line", state, t)
}

// NextTaskState is the state a trigger leads a task to, or ErrTransition.
func NextTaskState(state string, t Trigger) (string, error) {
	return taskMachine.next("task", state, t)
}
