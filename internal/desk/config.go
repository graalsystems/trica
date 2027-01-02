// Package desk is the optional service desk of trica: requests and incidents,
// their approvals and their hand-over, kept beside the inventory (ADR 0074).
package desk

import (
	"errors"
	"net/url"

	"github.com/graalsystems/trica/internal/desk/notify"
)

// Config is the "desk" section of the server configuration. No section, no
// desk. It holds references to secrets, never secrets. What is inside secrets is
// not checked until the story that reads it.
type Config struct {
	// DefinitionsDir holds the request types, groups and catalogues.
	DefinitionsDir string `yaml:"definitions_dir"`
	// PublicURL is the address of the portal, ConsoleURL that of the console:
	// what links in messages are built from.
	PublicURL  string `yaml:"public_url"`
	ConsoleURL string `yaml:"console_url"`
	// Webhooks are the destinations told about ticket events.
	Webhooks []notify.Webhook `yaml:"webhooks"`
	// Secrets names the credentials of the desk's providers, by reference.
	Secrets any `yaml:"secrets"`
	// Notify configures the messages sent to people.
	Notify *notify.Config `yaml:"notify"`
	// Attachments bounds what people may upload (ADR 0088).
	Attachments *AttachmentsConfig `yaml:"attachments"`
}

// AttachmentsConfig is the "desk.attachments" section.
type AttachmentsConfig struct {
	// DailyQuotaBytes is how many bytes one person may upload in a rolling 24 hours; the
	// default is DefaultDailyQuota.
	DailyQuotaBytes *int64 `yaml:"daily_quota_bytes"`
}

// DailyQuota is the bytes a person may upload in 24 hours.
func (c *Config) DailyQuota() int64 {
	if c == nil || c.Attachments == nil || c.Attachments.DailyQuotaBytes == nil {
		return DefaultDailyQuota
	}
	return *c.Attachments.DailyQuotaBytes
}

// Validate checks what the desk reads of the section.
func (c *Config) Validate() error {
	if c.DailyQuota() <= 0 {
		return errors.New("desk.attachments.daily_quota_bytes must be a positive number of bytes")
	}
	if err := notify.ValidateWebhooks(c.Webhooks); err != nil {
		return err
	}
	mail := false
	if c.Notify != nil {
		if err := c.Notify.Validate(); err != nil {
			return err
		}
		mail = c.Notify.SMTP != nil
	}
	if !mail && len(c.Webhooks) == 0 {
		return nil
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" {
		return errors.New("desk.public_url must be the http(s) address of the portal when desk.notify.smtp or desk.webhooks is set: messages carry a link")
	}
	return nil
}
