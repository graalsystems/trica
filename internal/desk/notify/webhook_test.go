package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebhookSettings(t *testing.T) {
	good := Webhook{Name: "a", URL: "https://hooks.example.com/x", Auth: AuthBearer, Secret: "file:/s"}
	if err := ValidateWebhooks([]Webhook{good}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateWebhooks([]Webhook{good, good}); err == nil {
		t.Error("two of one name")
	}
	for name, edit := range map[string]func(*Webhook){
		"no name":         func(h *Webhook) { h.Name = "" },
		"plain HTTP":      func(h *Webhook) { h.URL = "http://hooks.example.com/x" },
		"credentials":     func(h *Webhook) { h.URL = "https://u:p@hooks.example.com/x" },
		"auth":            func(h *Webhook) { h.Auth = "none" },
		"pasted secret":   func(h *Webhook) { h.Secret = "hunter2" },
		"no secret":       func(h *Webhook) { h.Secret = "" },
		"reserved header": func(h *Webhook) { h.Header = "Idempotency-Key" },
		"header":          func(h *Webhook) { h.Header = "a b" },
		"event":           func(h *Webhook) { h.Events = []string{"filed"} },
		"kind":            func(h *Webhook) { h.Kinds = []string{"change"} },
	} {
		h := good
		edit(&h)
		if err := ValidateWebhooks([]Webhook{h}); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Error(name, err)
		}
	}
}

func TestPosterFailuresQuoteNothing(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ca := range []string{"/nonexistent", empty} {
		if _, err := NewPoster(Webhook{Name: "a", CAFile: ca}); err == nil {
			t.Error(ca)
		}
	}
	f := NewFakeReceiver()
	defer f.Close()
	post := func(h Webhook) error {
		p, err := NewPoster(h)
		if err != nil {
			t.Fatal(err)
		}
		return p.Post(context.Background(), "1", []byte("{}"))
	}
	t.Setenv("HOOK_SECRET", "s3cret")
	// The certificate of the fake is nobody's: it is not reached.
	err := post(Webhook{URL: f.URL(), Auth: AuthBearer, Secret: "env:HOOK_SECRET"})
	if err == nil || strings.Contains(err.Error(), "127.0.0.1") {
		t.Error(err)
	}
	if err := post(Webhook{URL: f.URL(), Secret: "env:HOOK_UNSET"}); err == nil {
		t.Error("no secret")
	}
	if err := post(Webhook{URL: ":", Secret: "env:HOOK_SECRET"}); err == nil {
		t.Error("no address")
	}
	var status *StatusError
	if errors.As(err, &status) {
		t.Error("a status from nobody")
	}
	for code, refused := range map[int]bool{401: true, 404: true, 409: true, 422: true, 500: false, 429: false} {
		if (&StatusError{Code: code}).Refused() != refused {
			t.Error(code)
		}
	}
}
