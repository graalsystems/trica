// Package glpi is the client of the legacy REST API of a GLPI instance, used
// to hand a service desk request over to a provider: open one ticket, find it
// again, read where it stands.
//
// GLPI has no correlation key on a ticket, so trica's reference travels in the
// title, between square brackets, and CreateTicket searches for it before it
// creates anything. A creation whose answer was lost is therefore found again
// by the next attempt instead of being made twice.
//
// The package stands on its own: it knows nothing of the desk's model, stores
// nothing and writes no claim. Nothing of a ticket's text is logged or put in
// an error: identifiers, sizes and codes only.
//
// FakeGLPI is the in-process double the tests run against; testdata/README.md
// says what it was built from and what remains to check on a real instance.
package glpi
