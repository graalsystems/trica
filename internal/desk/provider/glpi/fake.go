package glpi

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/graalsystems/trica/internal/collect"
)

// What the fake accepts.
const (
	FakeAppToken  = "fake-app-token-0000~not-real"  //nolint:gosec // G101: the fixed token of an in-process fake, not a credential
	FakeUserToken = "fake-user-token-0000~not-real" //nolint:gosec // G101: the fixed token of an in-process fake
)

// FakeGLPI is a Mock served in process over TLS (use Config for a client that
// trusts it), with FakeAppToken and FakeUserToken. Its knobs are the Mock's.
type FakeGLPI struct {
	*Mock
	server *httptest.Server
	dir    string
}

// NewFake starts an empty instance.
func NewFake() (*FakeGLPI, error) {
	dir, err := os.MkdirTemp("", "glpi-fake-")
	if err != nil {
		return nil, err
	}
	for name, v := range map[string]string{"app-token": FakeAppToken, "user-token": FakeUserToken} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	f := &FakeGLPI{Mock: NewMock(MockOptions{}), dir: dir}
	f.server = httptest.NewTLSServer(f.Mock)
	return f, nil
}

// Close stops the server and removes the token files.
func (f *FakeGLPI) Close() {
	f.Mock.Close()
	f.server.Close()
	_ = os.RemoveAll(f.dir)
}

// Config is a configuration aimed at the fake.
func (f *FakeGLPI) Config() Config {
	return Config{
		BaseURL:    f.server.URL + "/apirest.php",
		AppToken:   collect.Secret("file:" + filepath.Join(f.dir, "app-token")),
		UserToken:  collect.Secret("file:" + filepath.Join(f.dir, "user-token")),
		HTTPClient: f.server.Client(),
		Timeout:    10 * time.Second,
	}
}
