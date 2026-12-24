// Package notify sends what the service desk tells people and other systems (ADR 0082):
// plain-text mails that carry a link and never the text of a ticket.
package notify

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"slices"
	"strings"

	"github.com/graalsystems/trica/internal/collect"
)

// Config is "desk.notify".
type Config struct {
	// Locales are the languages of a mail, en or fr, the first giving the subject. Empty: en.
	Locales []string `yaml:"locales"`
	// Admins are the addresses of the desk administrators: who is told what needs them.
	Admins []string `yaml:"admins"`
	// SMTP is the mail server. Nil: no mail is sent.
	SMTP *SMTP `yaml:"smtp"`
}

// Ways to protect the connection to the mail server.
const (
	TLSStartTLS = "starttls"
	TLSImplicit = "tls"
	TLSNone     = "none"
)

// SMTP is the mail server and the sender.
type SMTP struct {
	Host string `yaml:"host"`
	// Port defaults to 587, 465 with tls: tls.
	Port int `yaml:"port"`
	// TLS is starttls (default), tls or none. None carries no credentials.
	TLS string `yaml:"tls"`
	// CAFile holds the authorities that signed the server's certificate, when the
	// system's do not.
	CAFile string `yaml:"ca_file"`
	// From is the sender, an address or "Name <address>".
	From     string `yaml:"from"`
	Username string `yaml:"username"`
	// Password is a reference (file: or env:), never the value.
	Password collect.Secret `yaml:"password"`
}

// Validate checks the section.
func (c *Config) Validate() error {
	for _, l := range c.Locales {
		if !slices.Contains(Languages(), l) {
			return fmt.Errorf("desk.notify.locales: %q is not one of %s", l, strings.Join(Languages(), ", "))
		}
	}
	for _, a := range c.Admins {
		if !bare(a) {
			return errors.New("desk.notify.admins holds something that is not a bare e-mail address")
		}
	}
	if c.SMTP == nil {
		return nil
	}
	return c.SMTP.validate()
}

func bare(a string) bool {
	got, err := mail.ParseAddress(a)
	return err == nil && got.Address == a
}

func (s *SMTP) validate() error {
	if s.Host == "" || net.ParseIP(s.Host) == nil && strings.ContainsAny(s.Host, ":/ ") {
		return errors.New("desk.notify.smtp.host is the name or address of the mail server, without port")
	}
	if s.Port < 0 || s.Port > 65535 {
		return errors.New("desk.notify.smtp.port is not a port")
	}
	if _, err := mail.ParseAddress(s.From); err != nil {
		return errors.New("desk.notify.smtp.from must be an e-mail address")
	}
	switch s.TLS {
	case "", TLSStartTLS, TLSImplicit, TLSNone:
	default:
		return errors.New("desk.notify.smtp.tls is starttls, tls or none")
	}
	if (s.Username == "") != (s.Password == "") {
		return errors.New("desk.notify.smtp.username and password go together")
	}
	if p := string(s.Password); p != "" && !strings.HasPrefix(p, "file:") && !strings.HasPrefix(p, "env:") {
		return errors.New("desk.notify.smtp.password is a reference (file: or env:), never the value")
	}
	if s.TLS == TLSNone && s.Username != "" {
		return errors.New("desk.notify.smtp: no credentials over an unprotected connection (tls: none)")
	}
	return nil
}
