package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func targetsFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "targets.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCollectorCheck(t *testing.T) {
	good := targetsFile(t, `targets:
  - {kind: arista, name: sw-a1, address: "https://192.0.2.10", username: monitor, password: "file:/nonexistent/password"}
  - {kind: kubernetes, name: lab, address: in-cluster, options: {cluster: lab}}
`)
	out, err := runCmd(t, "collector", "check", "--targets", good)
	if err != nil || !strings.Contains(out, "targets: 2") {
		t.Fatalf("a good file: %q %v", out, err)
	}

	bad := targetsFile(t, `targets:
  - {kind: kubernetes, name: typo, address: in-cluster, options: {cluster: lab, no_such_option: true}}
  - {kind: nope, name: x}
  - {kind: kubernetes, name: nocluster, address: in-cluster}
  - {kind: arista, name: dom, address: "https://192.0.2.10", password: "env:P", domain: "a b"}
  - {kind: kubernetes, name: fine, address: in-cluster, options: {cluster: lab}}
`)
	out, err = runCmd(t, "collector", "check", "--targets", bad)
	if err == nil || !strings.Contains(err.Error(), "4 of 5 target(s)") {
		t.Fatalf("a bad file: %q %v", out, err)
	}
	for _, want := range []string{"no_such_option", `unknown collector kind "nope"`, "option cluster is required", "arista:dom", "domain"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q not reported: %s", want, out)
		}
	}

	for name, body := range map[string]string{
		"unknown key": "targets:\n  - {kind: arista, name: a, host: x}\n",
		"duplicate":   "targets:\n  - {kind: arista, name: a}\n  - {kind: arista, name: a}\n",
		"literal":     "targets:\n  - {kind: arista, name: a, password: hunter2}\n",
		"empty":       "",
		"no targets":  "targets: []\n",
	} {
		out, err := runCmd(t, "collector", "check", "--targets", targetsFile(t, body))
		if err == nil {
			t.Errorf("%s: accepted %q", name, out)
			continue
		}
		if strings.Contains(out+err.Error(), "hunter2") {
			t.Errorf("%s: the password is echoed: %v", name, err)
		}
	}
	for _, args := range [][]string{
		{"collector", "check"},
		{"collector", "check", "--targets", good, "extra"},
		{"collector", "check", "--targets", filepath.Join(t.TempDir(), "none")},
		{"collector", "check", "--no-such-flag"},
		{"collector", "chek", "--targets", good},
	} {
		if _, err := runCmd(t, args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestCollectorCheckContactsNothing(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			_ = c.Close()
		}
	}()
	addr := l.Addr().String()
	f := targetsFile(t, `targets:
  - {kind: arista, name: a, address: "https://`+addr+`", username: u, password: "env:P"}
  - {kind: redfish, name: b, address: "https://`+addr+`", username: u, password: "env:P"}
  - {kind: mikrotik, name: c, address: "`+addr+`", username: u, password: "env:P"}
  - {kind: kubernetes, name: d, address: "https://`+addr+`", password: "env:P", options: {cluster: lab}}
`)
	out, err := runCmd(t, "collector", "check", "--targets", f)
	_ = l.Close()
	<-done
	if err != nil {
		t.Fatalf("%q %v", out, err)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("%d connection(s) made by a check", n)
	}
}
