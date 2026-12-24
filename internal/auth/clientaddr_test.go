package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientAddrBehindTrustedProxies(t *testing.T) {
	trusted, err := ParseTrustedProxies([]string{"10.0.0.0/8", "fd00::/8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, peer string
		headers    []string
		want       string
	}{
		{"untrusted peer cannot forge", "192.0.2.1:1", []string{"198.51.100.7"}, "192.0.2.1"},
		{"trusted peer", "10.1.1.1:1", []string{"198.51.100.7"}, "198.51.100.7"},
		{"trusted peer without header", "10.1.1.1:1", nil, "10.1.1.1"},
		{"the client's own prefix is ignored", "10.1.1.1:1", []string{"203.0.113.9, 198.51.100.7"}, "198.51.100.7"},
		{"two proxies", "10.1.1.1:1", []string{"198.51.100.7, 10.2.2.2"}, "198.51.100.7"},
		{"several header lines", "10.1.1.1:1", []string{"203.0.113.9", "198.51.100.7", "10.2.2.2"}, "198.51.100.7"},
		{"only proxies", "10.1.1.1:1", []string{"10.3.3.3, 10.2.2.2"}, "10.3.3.3"},
		{"garbage", "10.1.1.1:1", []string{"unknown"}, "10.1.1.1"},
		{"garbage before a proxy", "10.1.1.1:1", []string{"198.51.100.7, x, 10.2.2.2"}, "10.2.2.2"},
		{"port in the header", "10.1.1.1:1", []string{"198.51.100.7:5000"}, "198.51.100.7"},
		{"IPv6", "[fd00::1]:1", []string{"2001:db8::7"}, "2001:db8::7"},
		{"v4-mapped peer", "[::ffff:10.1.1.1]:1", []string{"198.51.100.7"}, "198.51.100.7"},
		{"peer without port", "pipe", []string{"198.51.100.7"}, "pipe"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got string
			h := TrustProxies(trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientAddr(r) }))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = c.peer
			for _, v := range c.headers {
				req.Header.Add(ForwardedForHeader, v)
			}
			h.ServeHTTP(httptest.NewRecorder(), req)
			if got != c.want {
				t.Errorf("client %q, want %q", got, c.want)
			}
		})
	}
}

func TestWithoutTrustedProxiesTheHeaderIsIgnored(t *testing.T) {
	var got string
	h := TrustProxies(nil)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientAddr(r) }))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.1.1:1"
	req.Header.Set(ForwardedForHeader, "198.51.100.7")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "10.1.1.1" {
		t.Errorf("client %q, want the peer", got)
	}
}

func TestParseTrustedProxiesRejects(t *testing.T) {
	for _, s := range []string{"10.0.0.1", "proxy.example.test", "10.0.0.0/33", ""} {
		if _, err := ParseTrustedProxies([]string{s}); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}
