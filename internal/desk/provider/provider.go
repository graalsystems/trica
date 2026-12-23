// Package provider is how the service desk hands a task to an outside party (ADR 0074):
// the port the adapters implement, the text that leaves, and the manual adapter, where a
// person does the handing over. It knows nothing of the desk's tables.
package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// Request is what is handed to a provider. It holds nothing but this.
type Request struct {
	// Reference identifies the hand-off, such as REQ-000012/2: an adapter that delivers
	// uses it to find what an earlier attempt already made.
	Reference string
	// Title is the subject.
	Title string
	// Body is plain text.
	Body string
}

// Digest fingerprints the request, so that what a person read can be told from what would
// be sent.
func (r Request) Digest() string {
	raw, _ := json.Marshal([]string{r.Reference, r.Title, r.Body}) // strings always marshal
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Receipt is how the provider knows a request.
type Receipt struct {
	// Reference is empty while none is known: sent, reference pending.
	Reference string
	// URL leads to the request at the provider, when there is a way to build it.
	URL string
}

var (
	// ErrManual says the adapter delivers nothing: a person does.
	ErrManual = errors.New("provider: delivery is a person's")
	// ErrReference says a text cannot be a reference of this provider.
	ErrReference = errors.New("provider: not a reference of this provider")
)

// Port is one provider, through its adapter.
type Port interface {
	// Automatic says whether the desk delivers a request itself. Otherwise a person does,
	// and says so.
	Automatic() bool
	// Deliver hands a request over. It must be safe to repeat with the same Reference.
	Deliver(ctx context.Context, r Request) (Receipt, error)
	// Accept checks a reference of the provider and builds what goes with it.
	Accept(reference string) (Receipt, error)
}
