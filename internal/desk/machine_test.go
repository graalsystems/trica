package desk_test

import (
	"errors"
	"testing"

	"github.com/graalsystems/trica/internal/desk"
)

// Every state takes exactly the triggers listed here; every other pair is refused.
func TestStateMachines(t *testing.T) {
	type from struct {
		state   string
		trigger desk.Trigger
	}
	for _, m := range []struct {
		name     string
		next     func(string, desk.Trigger) (string, error)
		states   []string
		triggers []desk.Trigger
		moves    map[from]string
	}{
		{
			name: "ticket", next: desk.NextTicketState,
			states:   []string{"awaiting_approval", "open", "in_progress", "on_hold", "resolved", "closed", "rejected", "cancelled"},
			triggers: []desk.Trigger{"approved", "rejected", "cancel", "start", "hold", "resume", "resolve", "reopen", "close"},
			moves: map[from]string{
				{"awaiting_approval", "approved"}: "open",
				{"awaiting_approval", "rejected"}: "rejected",
				{"awaiting_approval", "cancel"}:   "cancelled",
				{"open", "start"}:                 "in_progress",
				{"open", "hold"}:                  "on_hold",
				{"open", "resolve"}:               "resolved",
				{"open", "cancel"}:                "cancelled",
				{"in_progress", "hold"}:           "on_hold",
				{"in_progress", "resolve"}:        "resolved",
				{"in_progress", "cancel"}:         "cancelled",
				{"on_hold", "resume"}:             "in_progress",
				{"on_hold", "resolve"}:            "resolved",
				{"on_hold", "cancel"}:             "cancelled",
				{"resolved", "reopen"}:            "in_progress",
				{"resolved", "close"}:             "closed",
			},
		},
		{
			name: "approval", next: desk.NextApprovalState,
			states:   []string{"pending", "requested", "approved", "rejected", "cancelled"},
			triggers: []desk.Trigger{"request", "approve", "reject", "cancel", "timeout"},
			moves: map[from]string{
				{"pending", "request"}:   "requested",
				{"pending", "cancel"}:    "cancelled",
				{"requested", "approve"}: "approved",
				{"requested", "reject"}:  "rejected",
				{"requested", "cancel"}:  "cancelled",
			},
		},
		{
			name: "task", next: desk.NextTaskState,
			states:   []string{"pending", "open", "waiting_external", "done", "cancelled"},
			triggers: []desk.Trigger{"open", "send", "done", "cancel"},
			moves: map[from]string{
				{"pending", "open"}:            "open",
				{"pending", "cancel"}:          "cancelled",
				{"open", "send"}:               "waiting_external",
				{"open", "done"}:               "done",
				{"open", "cancel"}:             "cancelled",
				{"waiting_external", "done"}:   "done",
				{"waiting_external", "cancel"}: "cancelled",
			},
		},
	} {
		for _, state := range append(m.states, "", "unknown") {
			for _, trigger := range append(m.triggers, "") {
				got, err := m.next(state, trigger)
				want, ok := m.moves[from{state, trigger}]
				switch {
				case ok && (err != nil || got != want):
					t.Errorf("%s %s --%s--> %q, %v; want %q", m.name, state, trigger, got, err, want)
				case !ok && !errors.Is(err, desk.ErrTransition):
					t.Errorf("%s %s --%s--> %q, %v; want a refusal", m.name, state, trigger, got, err)
				}
			}
		}
	}
}
