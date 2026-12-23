package provider

import (
	"context"
	"net/url"
	"regexp"
	"strings"
)

// Manual is the adapter where a person hands the request over, by pasting its text, and
// types back the reference they were given. It is always available.
type Manual struct {
	// LinkTemplate builds the link to a request from "{ref}"; empty gives none.
	LinkTemplate string
	// RefPattern, when set, is the regular expression a whole reference matches.
	RefPattern string
}

// reference is what a reference may look like whatever the provider: no space and no "@",
// so that neither a sentence nor an address is kept as one.
var reference = regexp.MustCompile(`^[A-Za-z0-9#][A-Za-z0-9_.:/#-]{0,99}$`)

// Automatic is false.
func (Manual) Automatic() bool { return false }

// Deliver does nothing.
func (Manual) Deliver(context.Context, Request) (Receipt, error) { return Receipt{}, ErrManual }

// Accept takes a typed reference.
func (m Manual) Accept(ref string) (Receipt, error) {
	if !reference.MatchString(ref) {
		return Receipt{}, ErrReference
	}
	if m.RefPattern != "" {
		p, err := regexp.Compile(`^(?:` + m.RefPattern + `)$`)
		if err != nil || !p.MatchString(ref) {
			return Receipt{}, ErrReference
		}
	}
	out := Receipt{Reference: ref}
	if m.LinkTemplate != "" {
		escaped := strings.ReplaceAll(url.QueryEscape(ref), "+", "%20")
		out.URL = strings.ReplaceAll(m.LinkTemplate, "{ref}", escaped)
	}
	return out, nil
}
