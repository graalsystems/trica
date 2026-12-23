package glpi

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// The kinds of failure. Every error of a request matches exactly one of them
// with errors.Is; ErrNotFound is also an ErrRejected.
var (
	// ErrUnauthorized: the instance refused the credentials (401).
	ErrUnauthorized = errors.New("glpi: not authorized")
	// ErrRejected: any other 4xx. The same request will be refused again.
	ErrRejected = errors.New("glpi: request rejected")
	// ErrNotFound: 404.
	ErrNotFound = errors.New("glpi: not found")
	// ErrServer: 5xx.
	ErrServer = errors.New("glpi: server error")
	// ErrUnreadable: an answer that is not what the API answers. After a
	// creation, the ticket may exist.
	ErrUnreadable = errors.New("glpi: unreadable answer")
	// ErrUnreachable: no answer (connection, TLS, timeout, cancellation).
	// After a creation, the ticket may exist.
	ErrUnreachable = errors.New("glpi: unreachable")
)

// Error is a failed request. It carries the operation, the HTTP status and the
// API's error code, never the API's message, which may quote the request.
type Error struct {
	// Op is the operation: initSession, search, create, get, killSession.
	Op string
	// Status is the HTTP status, 0 when there was no answer.
	Status int
	// Code is the API's error code ("ERROR_..."), when it gave one.
	Code string

	kind  error
	cause error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s", e.kind.Error(), e.Op)
	if e.Status != 0 {
		fmt.Fprintf(&b, ", HTTP %d", e.Status)
	}
	if e.Code != "" {
		b.WriteString(", " + e.Code)
	}
	b.WriteString(")")
	if e.cause != nil {
		b.WriteString(": " + e.cause.Error())
	}
	return b.String()
}

// Is matches the kind of the failure.
func (e *Error) Is(target error) bool {
	return target == e.kind || (target == ErrRejected && e.kind == ErrNotFound)
}

// Unwrap gives the transport cause (context.DeadlineExceeded, for instance).
func (e *Error) Unwrap() error { return e.cause }

var apiCode = regexp.MustCompile(`^ERROR[A-Z0-9_]{0,80}$`)

// statusKind classifies a status that is not a success.
func statusKind(status int) error {
	switch {
	case status == http.StatusUnauthorized:
		return ErrUnauthorized
	case status == http.StatusNotFound:
		return ErrNotFound
	case status >= 400 && status < 500:
		return ErrRejected
	case status >= 500:
		return ErrServer
	default:
		// A redirect, or a success the operation does not expect.
		return ErrUnreadable
	}
}

// scrub drops the URL of a transport error and any credential from its text.
func scrub(err error, secrets ...string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	if msg != err.Error() {
		return errors.New(msg)
	}
	return err
}
