package notify

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
)

// FakeReceiver is a webhook receiver for tests: it keeps what it gets and answers as told.
type FakeReceiver struct {
	server *httptest.Server
	mu     sync.Mutex
	status int
	got    []Posted
}

// Posted is one request the fake got.
type Posted struct {
	Path   string
	Header http.Header
	Body   []byte
}

// NewFakeReceiver serves HTTPS on the loopback.
func NewFakeReceiver() *FakeReceiver {
	f := &FakeReceiver{status: http.StatusAccepted}
	f.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.got = append(f.got, Posted{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
		if f.status/100 == 3 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(f.status)
	}))
	return f
}

// URL of the receiver.
func (f *FakeReceiver) URL() string { return f.server.URL }

// WriteCA writes the certificate that trusts the receiver to a file.
func (f *FakeReceiver) WriteCA(path string) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0o600)
}

// Answer makes the next requests get this status.
func (f *FakeReceiver) Answer(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

// Posted returns what was received so far.
func (f *FakeReceiver) Posted() []Posted {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Posted(nil), f.got...)
}

// Close stops the server.
func (f *FakeReceiver) Close() { f.server.Close() }
