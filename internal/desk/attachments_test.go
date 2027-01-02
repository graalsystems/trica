package desk

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	pdfBytes  = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	elfBytes  = []byte("\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x03\x00>\x00")
)

// The type comes from the content. The name and the header a client gives are not even
// parameters, which the table shows by what it does not pass.
func TestSniffType(t *testing.T) {
	longText := append(bytes.Repeat([]byte("a"), 600), 0) // the NUL is past what the sniffer reads
	for name, c := range map[string]struct {
		in   []byte
		want string
		err  bool
	}{
		"png":             {pngBytes, TypePNG, false},
		"pdf":             {pdfBytes, TypePDF, false},
		"jpeg":            {jpegBytes, TypeJPEG, false},
		"text":            {[]byte("a quote\nfor 3 screens, 12 € each\r\n\t"), TypeText, false},
		"utf-8":           {[]byte("très bien — ok"), TypeText, false},
		"executable":      {elfBytes, "", true},
		"empty":           {nil, "", true},
		"nul in text":     {[]byte("abc\x00def"), "", true},
		"nul after 512":   {longText, "", true},
		"escape sequence": {[]byte("abc\x1b[31mred"), "", true},
		"html":            {[]byte("<html><body>hi</body></html>"), "", true},
		// Text, and so served as text, never as an image.
		"svg":           {[]byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>"), TypeText, false},
		"invalid utf-8": {[]byte("abc\xff\xfeabc"), "", true},
		"zip":           {[]byte("PK\x03\x04\x14\x00\x00\x00"), "", true},
	} {
		got, err := SniffType(c.in)
		if (err != nil) != c.err || got != c.want || (err != nil && !errors.Is(err, ErrAttachmentType)) {
			t.Errorf("%s: got %q, %v; want %q (error: %v)", name, got, err, c.want, c.err)
		}
	}
}

func TestCleanAttachmentName(t *testing.T) {
	for name, c := range map[string]struct {
		in, want string
		ok       bool
	}{
		"plain":        {"quote.pdf", "quote.pdf", true},
		"spaces":       {"my quote 2.pdf", "my quote 2.pdf", true},
		"unicode":      {"devis été.pdf", "devis été.pdf", true},
		"path":         {"../../etc/passwd", "passwd", true},
		"windows path": {`C:\Users\a\q.pdf`, "q.pdf", true},
		"quote":        {`a"b.pdf`, `a"b.pdf`, true},
		"line ends":    {"a\r\nSet-Cookie: x=1.pdf", "aSet-Cookie: x=1.pdf", true},
		"control":      {"a\x00b\x07.txt", "ab.txt", true},
		"only a path":  {"dir/", "", false},
		"dots":         {"..", "", false},
		"empty":        {"", "", false},
		"too long":     {strings.Repeat("é", 256), "", false},
		"longest":      {strings.Repeat("é", 255), strings.Repeat("é", 255), true},
		"bad utf-8":    {"a\xffb.pdf", "ab.pdf", true},
	} {
		got, ok := CleanAttachmentName(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %q, %v; want %q, %v", name, got, ok, c.want, c.ok)
		}
	}
}

// A name cannot end the header or start another.
func TestContentDispositionHoldsAnyName(t *testing.T) {
	for _, name := range []string{"q.pdf", `a"b.pdf`, "a;b=c.pdf", `back\slash.pdf`, "é.pdf", "a b.pdf", "a\r\nX-Evil: 1", "a/b"} {
		clean, ok := CleanAttachmentName(name)
		if !ok {
			continue
		}
		v := ContentDisposition(clean)
		if !strings.HasPrefix(v, "attachment") || strings.ContainsAny(v, "\r\n") {
			t.Errorf("%q: %q", name, v)
		}
	}
	if got := ContentDisposition(`a"b.pdf`); got != `attachment; filename="a\"b.pdf"` {
		t.Errorf("quote: %q", got)
	}
	if got := ContentDisposition("q.pdf"); got != "attachment; filename=q.pdf" {
		t.Errorf("plain: %q", got)
	}
}

func TestDecisionDigest(t *testing.T) {
	const form = "sha256:aaaa"
	a, b := SumBytes([]byte("a")), SumBytes([]byte("b"))
	one := []AttachmentRef{{"quote", a}}
	if got := DecisionDigest(form, nil); got != form {
		t.Errorf("without attachment: %q, want the form digest", got)
	}
	d := DecisionDigest(form, one)
	if d == form || !strings.HasPrefix(d, "sha256:") {
		t.Errorf("with one: %q", d)
	}
	if DecisionDigest(form, []AttachmentRef{{"quote", b}}) == d {
		t.Error("another content, the same digest")
	}
	if DecisionDigest(form, []AttachmentRef{{"other", a}}) == d {
		t.Error("another field, the same digest")
	}
	if DecisionDigest(form, append(slicesClone(one), AttachmentRef{"", b})) == d {
		t.Error("one more attachment, the same digest")
	}
	if DecisionDigest("sha256:bbbb", one) == d {
		t.Error("another form, the same digest")
	}
	ab := []AttachmentRef{{"x", a}, {"y", b}}
	ba := []AttachmentRef{{"y", b}, {"x", a}}
	if DecisionDigest(form, ab) != DecisionDigest(form, ba) || AttachmentsDigest(ab) != AttachmentsDigest(ba) {
		t.Error("the order changes the digest")
	}
	if ab[0].Field != "x" {
		t.Error("the input was sorted in place")
	}
	// One byte of content is one hash.
	if SumBytes([]byte("abc")) == SumBytes([]byte("abd")) {
		t.Error("collision")
	}
}

func slicesClone(r []AttachmentRef) []AttachmentRef { return append([]AttachmentRef(nil), r...) }

func TestFileCounts(t *testing.T) {
	cond := func(y string) *Condition {
		var c Condition
		if err := yaml.Unmarshal([]byte(y), &c); err != nil {
			t.Fatal(err)
		}
		return &c
	}
	f := &Field{Key: "quote", Kind: "file", MinFiles: 1, MaxFiles: 3, MinFilesIf: []MinFilesIf{{When: cond("{equals: {entity: fr}}"), Min: 2}}}
	fr := Answers{Values: map[string]any{"entity": "fr"}}
	de := Answers{Values: map[string]any{"entity": "de"}}
	if got := f.MinFileCount(fr); got != 2 {
		t.Errorf("condition holds: %d", got)
	}
	if got := f.MinFileCount(de); got != 1 {
		t.Errorf("condition does not hold: %d", got)
	}
	if got := (&Field{Kind: "file"}).MaxFileCount(); got != 1 {
		t.Errorf("max absent: %d", got)
	}
	if got := (&Field{Kind: "file", Required: true}).MinFileCount(de); got != 1 {
		t.Errorf("required: %d", got)
	}
	if got := f.MaxFileCount(); got != 3 {
		t.Errorf("max: %d", got)
	}
}
