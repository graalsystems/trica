package glpi

// State is where a provider ticket stands, in trica's words.
type State string

// The states a GLPI status code maps to.
const (
	// StateNew: received, nobody works on it yet (1).
	StateNew State = "new"
	// StateInProgress: assigned or planned (2, 3).
	StateInProgress State = "in_progress"
	// StateWaiting: on hold on their side (4).
	StateWaiting State = "waiting"
	// StateApproval: waiting for an approval on their side (10, from major 11).
	StateApproval State = "approval"
	// StateSolved: solved (5).
	StateSolved State = "solved"
	// StateClosed: closed (6).
	StateClosed State = "closed"
	// StateUnknown: any other value. It is reported with its code, never
	// treated as a failure.
	StateUnknown State = "unknown"
)

// StateOf maps a status code.
func StateOf(code int) State {
	switch code {
	case 1:
		return StateNew
	case 2, 3:
		return StateInProgress
	case 4:
		return StateWaiting
	case 5:
		return StateSolved
	case 6:
		return StateClosed
	case 10:
		return StateApproval
	default:
		return StateUnknown
	}
}
