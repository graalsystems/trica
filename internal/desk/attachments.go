package desk

// What is uploaded to a ticket (ADR 0088): bytes written by one person and served to others,
// so nothing of them is believed. The type is decided by looking at the content, the name is
// data, and the digest of a decision covers what it approved.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The limits of an attachment. The daily quota is configured (Config.DailyQuota).
const (
	MaxAttachmentBytes       = 10 << 20
	MaxTicketAttachmentBytes = 25 << 20
	// DefaultDailyQuota is what a person may upload in a rolling 24 hours.
	DefaultDailyQuota = 50 << 20
	// PendingLifetime is how long an upload nobody referenced is kept.
	PendingLifetime = 24 * time.Hour
	// MaxAttachmentName is the length of a name, in characters.
	MaxAttachmentName = 255
)

// The media types that are accepted, as stored. Only these.
const (
	TypePDF  = "application/pdf"
	TypePNG  = "image/png"
	TypeJPEG = "image/jpeg"
	TypeText = "text/plain; charset=utf-8"
)

var (
	// ErrAttachmentTooLarge says a file is over MaxAttachmentBytes.
	ErrAttachmentTooLarge = errors.New("attachment-too-large")
	// ErrAttachmentType says the content is not a PDF, a PNG, a JPEG or plain text.
	ErrAttachmentType = errors.New("attachment-type")
	// ErrAttachmentTicketFull says a ticket would hold more than MaxTicketAttachmentBytes.
	ErrAttachmentTicketFull = errors.New("attachment-ticket-full")
	// ErrAttachmentQuota says the person uploaded their daily quota.
	ErrAttachmentQuota = errors.New("attachment-quota")
	// ErrAttachmentClosed says the ticket is over: it takes no new attachment.
	ErrAttachmentClosed = errors.New("attachment-closed")
	// ErrDecisionChanged says what an approver read is no longer what would be approved.
	ErrDecisionChanged = errors.New("decision-changed")
)

// QuotaError is ErrAttachmentQuota with the time after which the person may upload again.
type QuotaError struct{ RetryAfter time.Duration }

func (e *QuotaError) Error() string { return ErrAttachmentQuota.Error() }

// Unwrap makes errors.Is(err, ErrAttachmentQuota) hold.
func (e *QuotaError) Unwrap() error { return ErrAttachmentQuota }

// SniffType says what the content is, from the content alone: never from a name or from what
// the client declared. Plain text is valid UTF-8 without a NUL or a control character but
// line ends and tabs. It returns ErrAttachmentType for anything else, an empty file too.
func SniffType(b []byte) (string, error) {
	if len(b) == 0 {
		return "", ErrAttachmentType
	}
	switch detected := http.DetectContentType(b); {
	case detected == TypePDF, detected == TypePNG, detected == TypeJPEG:
		return detected, nil
	case strings.HasPrefix(detected, "text/plain") && plainText(b):
		return TypeText, nil
	}
	return "", ErrAttachmentType
}

// plainText says the whole content is text, not only the first bytes the sniffer reads.
func plainText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

// CleanAttachmentName makes what a client calls a file into a name to keep: the last part of
// a path, without control characters, at most MaxAttachmentName characters. It says false for
// a name that is too long or empty once cleaned.
func CleanAttachmentName(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "")
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." || utf8.RuneCountInString(s) > MaxAttachmentName {
		return "", false
	}
	return s, true
}

// ContentDisposition is the header that makes a browser save a file, never show it, with the
// name encoded as RFC 6266 and RFC 2231 say: a name cannot break out of the header.
func ContentDisposition(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return "attachment"
}

// AttachmentRef is what a digest keeps of an attachment: the field it answers (empty when it
// was added to the ticket) and the SHA-256 of its bytes, in hexadecimal.
type AttachmentRef struct {
	Field  string
	SHA256 string
}

// SumBytes is the SHA-256 of some bytes, in hexadecimal.
func SumBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// AttachmentsDigest fingerprints a set of attachments, whatever the order they are given in.
func AttachmentsDigest(refs []AttachmentRef) string {
	sorted := slices.Clone(refs)
	slices.SortFunc(sorted, func(a, b AttachmentRef) int {
		if c := strings.Compare(a.Field, b.Field); c != 0 {
			return c
		}
		return strings.Compare(a.SHA256, b.SHA256)
	})
	h := sha256.New()
	for _, r := range sorted {
		h.Write([]byte(r.Field + "\x00" + r.SHA256 + "\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// DecisionDigest is what a decision keeps of what it decided on: the digest of the form when
// the ticket has no attachment, so that an approval of such a ticket reads as it always did,
// else the digest of the form and of the attachments together. It is the only value written
// as the digest of a decision.
func DecisionDigest(formDigest string, refs []AttachmentRef) string {
	if len(refs) == 0 {
		return formDigest
	}
	sum := sha256.Sum256([]byte(formDigest + AttachmentsDigest(refs)))
	return "sha256:" + hex.EncodeToString(sum[:])
}
