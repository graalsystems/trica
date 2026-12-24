package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"sync"
)

// FakeSMTP is a mail server for tests: it keeps what it is sent and can be told to refuse.
type FakeSMTP struct {
	// TLS, when set, makes the server offer STARTTLS with this configuration.
	TLS *tls.Config

	l        net.Listener
	mu       sync.Mutex
	refusing int
	received []Received
	auths    []string
}

// Received is one mail the fake accepted.
type Received struct {
	From, To string
	Subject  string
	Body     string
	// Raw is the message as it came, headers included.
	Raw    string
	Secure bool
}

// NewFakeSMTP listens on the loopback. conf, when not nil, offers STARTTLS.
func NewFakeSMTP(conf *tls.Config) (*FakeSMTP, error) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &FakeSMTP{TLS: conf, l: l}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f, nil
}

// Close stops the server.
func (f *FakeSMTP) Close() error { return f.l.Close() }

// Port it listens on, at 127.0.0.1.
func (f *FakeSMTP) Port() int { return f.l.Addr().(*net.TCPAddr).Port }

// Refuse makes every recipient be refused with this code, quoting the address as real
// servers do; 0 accepts again.
func (f *FakeSMTP) Refuse(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusing = code
}

// Received returns the mails accepted so far.
func (f *FakeSMTP) Received() []Received {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Received(nil), f.received...)
}

// Auths returns the AUTH lines received.
func (f *FakeSMTP) Auths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

func (f *FakeSMTP) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	reply := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
	reply("220 fake ESMTP")
	var from, to string
	secure := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			if f.TLS != nil && !secure {
				reply("250-fake")
				reply("250 STARTTLS")
			} else {
				reply("250-fake")
				reply("250 AUTH PLAIN")
			}
		case "STARTTLS":
			if f.TLS == nil {
				reply("502 not offered")
				continue
			}
			reply("220 go ahead")
			t := tls.Server(conn, f.TLS)
			conn, r, secure = t, bufio.NewReader(t), true
		case "AUTH":
			f.mu.Lock()
			f.auths = append(f.auths, rest)
			f.mu.Unlock()
			reply("235 ok")
		case "MAIL":
			from = between(rest)
			reply("250 ok")
		case "RCPT":
			to = between(rest)
			f.mu.Lock()
			code := f.refusing
			f.mu.Unlock()
			if code != 0 {
				reply(strconv.Itoa(code) + " no mailbox for " + to)
				continue
			}
			reply("250 ok")
		case "DATA":
			reply("354 go")
			var raw strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				raw.WriteString(strings.TrimPrefix(l, "."))
			}
			f.keep(from, to, raw.String(), secure)
			reply("250 ok")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

func between(s string) string {
	_, s, _ = strings.Cut(s, "<")
	s, _, _ = strings.Cut(s, ">")
	return s
}

func (f *FakeSMTP) keep(from, to, raw string, secure bool) {
	got := Received{From: from, To: to, Raw: raw, Secure: secure}
	if m, err := mail.ReadMessage(strings.NewReader(raw)); err == nil {
		got.Subject, _ = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
		body, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
		got.Body = strings.ReplaceAll(string(body), "\r\n", "\n")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.received = append(f.received, got)
}
