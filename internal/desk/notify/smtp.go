package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"time"
)

// Message is one mail to one person.
type Message struct {
	// ID tells the message apart: the same for every attempt.
	ID      string
	To      string
	Subject string
	Body    string
}

// Sender delivers mails.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// SendError is why a mail did not leave. It says at which step and with what code, never
// what the server answered: an answer may quote addresses.
type SendError struct {
	Step string
	Code int // the SMTP code, 0 when the server gave none
}

func (e *SendError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("smtp: %s: code %d", e.Step, e.Code)
	}
	return "smtp: " + e.Step + " failed"
}

func failed(step string, err error) error {
	out := &SendError{Step: step}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		out.Code = reply.Code
	}
	return out
}

// sendTimeout bounds one delivery, from the connection to the goodbye.
const sendTimeout = 30 * time.Second

type smtpSender struct {
	cfg  SMTP
	from *mail.Address
	tls  *tls.Config
}

// NewSMTP returns the sender of a mail server. The password is read at each delivery, so
// that a rotated one is taken up.
func NewSMTP(c SMTP) (Sender, error) {
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		return nil, fmt.Errorf("desk.notify.smtp.from: %w", err)
	}
	if c.TLS == "" {
		c.TLS = TLSStartTLS
	}
	if c.Port == 0 {
		c.Port = 587
		if c.TLS == TLSImplicit {
			c.Port = 465
		}
	}
	conf := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("desk.notify.smtp.ca_file: %w", err)
		}
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("desk.notify.smtp.ca_file holds no certificate")
		}
	}
	return &smtpSender{cfg: c, from: from, tls: conf}, nil
}

func (s *smtpSender) Send(ctx context.Context, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	raw, err := s.compose(m)
	if err != nil {
		return err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port)))
	if err != nil {
		return failed("connect", err)
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return failed("connect", err)
	}
	if s.cfg.TLS == TLSImplicit {
		conn = tls.Client(conn, s.tls)
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return failed("greeting", err)
	}
	if s.cfg.TLS == TLSStartTLS {
		// Required: a server that does not offer it gets nothing.
		if err := c.StartTLS(s.tls); err != nil {
			return failed("starttls", err)
		}
	}
	if s.cfg.Username != "" {
		password, err := s.cfg.Password.Resolve()
		if err != nil {
			return &SendError{Step: "password"}
		}
		if err := c.Auth(smtp.PlainAuth("", s.cfg.Username, password, s.cfg.Host)); err != nil {
			return failed("auth", err)
		}
	}
	if err := c.Mail(s.from.Address); err != nil {
		return failed("from", err)
	}
	if err := c.Rcpt(m.To); err != nil {
		return failed("recipient", err)
	}
	w, err := c.Data()
	if err != nil {
		return failed("data", err)
	}
	if _, err := w.Write(raw); err != nil {
		return failed("data", err)
	}
	if err := w.Close(); err != nil {
		return failed("data", err)
	}
	// The message is accepted: a failing goodbye does not send it again.
	_ = c.Quit()
	return nil
}

func (s *smtpSender) compose(m Message) ([]byte, error) {
	to, err := mail.ParseAddress(m.To)
	if err != nil {
		return nil, &SendError{Step: "recipient address"}
	}
	domain := s.from.Address[strings.LastIndexByte(s.from.Address, '@')+1:]
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", s.from.String()},
		{"To", to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<desk." + m.ID + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
		{"Auto-Submitted", "auto-generated"},
	} {
		if strings.ContainsAny(h[1], "\r\n") {
			return nil, &SendError{Step: "header"}
		}
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b)
	if _, err := q.Write([]byte(m.Body)); err != nil {
		return nil, err
	}
	if err := q.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
