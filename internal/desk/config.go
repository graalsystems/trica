// Package desk is the optional service desk of trica: requests and incidents,
// their approvals and their hand-over, kept beside the inventory (ADR 0074).
// For now it holds the configuration block; the module serves nothing yet.
package desk

// Config is the "desk" section of the server configuration. No section, no
// desk. It holds references to secrets, never secrets. The keys are read and
// checked for spelling; nothing uses them yet, and what is inside webhooks,
// secrets and notify is not checked until the story that reads it.
type Config struct {
	// DefinitionsDir holds the request types, groups and catalogues.
	DefinitionsDir string `yaml:"definitions_dir"`
	// PublicURL is the address of the portal, ConsoleURL that of the console:
	// what links in messages are built from.
	PublicURL  string `yaml:"public_url"`
	ConsoleURL string `yaml:"console_url"`
	// Webhooks are the destinations told about ticket events.
	Webhooks []any `yaml:"webhooks"`
	// Secrets names the credentials of the desk's providers, by reference.
	Secrets any `yaml:"secrets"`
	// Notify configures the messages sent to people.
	Notify any `yaml:"notify"`
}
