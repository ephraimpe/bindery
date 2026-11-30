package kindle

import (
	"bytes"
	"errors"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestNormalizeAddress(t *testing.T) {
	ok := map[string]string{
		"reader_123@kindle.com":   "reader_123@kindle.com",
		" Reader@Kindle.COM ":     "Reader@kindle.com",
		"someone@free.kindle.com": "someone@free.kindle.com",
		"me@gmail.com":            "me@gmail.com",
	}
	for in, want := range ok {
		got, err := NormalizeAddress(in)
		if err != nil || got != want {
			t.Errorf("NormalizeAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"", "plain", "a@b", "Ann <a@kindle.com>", "a@kindle.com, b@kindle.com",
		"a@kindle.com\r\nBcc: x@evil.com", "a@kindle.com\nX: y", "<a@kindle.com>", "a@@kindle.com",
		"a@kindle.com;b@kindle.com", "\"a b\"@kindle.com",
	}
	for _, in := range bad {
		if got, err := NormalizeAddress(in); err == nil {
			t.Errorf("NormalizeAddress(%q) = %q, want an error", in, got)
		}
	}
}

func TestNormalizeKindleAddress(t *testing.T) {
	if _, err := NormalizeKindleAddress("me@kindle.com"); err != nil {
		t.Errorf("kindle.com refused: %v", err)
	}
	if _, err := NormalizeKindleAddress("me@free.kindle.com"); err != nil {
		t.Errorf("free.kindle.com refused: %v", err)
	}
	if _, err := NormalizeKindleAddress("me@gmail.com"); !errors.Is(err, ErrNotKindle) {
		t.Errorf("gmail.com: err = %v, want ErrNotKindle", err)
	}
	if _, err := NormalizeKindleAddress("me@notkindle.com"); !errors.Is(err, ErrNotKindle) {
		t.Errorf("notkindle.com: err = %v, want ErrNotKindle", err)
	}
	if _, err := NormalizeKindleAddress("me@kindle.com.evil.com"); !errors.Is(err, ErrNotKindle) {
		t.Errorf("kindle.com.evil.com: err = %v, want ErrNotKindle", err)
	}
}

func TestPickFile(t *testing.T) {
	cases := []struct {
		paths    []string
		want     string
		whyMatch string
	}{
		{[]string{"/l/a.mobi", "/l/a.pdf", "/l/a.epub"}, "/l/a.epub", ""},
		{[]string{"/l/a.PDF", "/l/a.azw3"}, "/l/a.PDF", ""},
		{[]string{"/l/a.docx"}, "/l/a.docx", ""},
		{[]string{"/l/a.azw3"}, "", "AZW3"},
		{[]string{"/l/a.mobi", "/l/a.azw3"}, "", "MOBI, AZW3"},
		{[]string{"/l/a.cbz"}, "", "EPUB, PDF or DOCX"},
		{nil, "", "no ebook file"},
	}
	for _, c := range cases {
		got, why := PickFile(c.paths)
		if got != c.want {
			t.Errorf("PickFile(%v) = %q, want %q", c.paths, got, c.want)
		}
		if c.whyMatch != "" && !strings.Contains(why, c.whyMatch) {
			t.Errorf("PickFile(%v) reason %q, want it to mention %q", c.paths, why, c.whyMatch)
		}
	}
}

func TestAttachmentName(t *testing.T) {
	if got := AttachmentName("The Hobbit: There and Back Again", "/x/y.EPUB"); got != "The Hobbit There and Back Again.epub" {
		t.Errorf("got %q", got)
	}
	if got := AttachmentName("\r\n", "/x/y.pdf"); got != "book.pdf" {
		t.Errorf("got %q", got)
	}
	if got := AttachmentName("Café Müller", "/x/y.epub"); got != "Café Müller.epub" {
		t.Errorf("got %q", got)
	}
}

func TestBuildMessageRoundTrips(t *testing.T) {
	data := bytes.Repeat([]byte("epub-bytes-"), 1000)
	raw, err := BuildMessage("sender@gmail.com", "reader@kindle.com", Message{
		To:          "reader@kindle.com",
		Subject:     "Dune\r\nBcc: evil@example.com",
		Body:        "Sent by Bindery\n.leading dot",
		Filename:    "Dune.epub",
		ContentType: "application/epub+zip",
		Data:        data,
	}, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line longer than SMTP allows: %d", len(line))
		}
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("subject injected a header: %q", line)
		}
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Header.Get("To"); got != "reader@kindle.com" {
		t.Errorf("To = %q", got)
	}
	dec := new(mime.WordDecoder)
	subj, err := dec.DecodeHeader(m.Header.Get("Subject"))
	if err != nil || strings.ContainsAny(subj, "\r\n") || !strings.HasPrefix(subj, "Dune") {
		t.Errorf("Subject = %q, %v", subj, err)
	}
	mt, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/mixed" {
		t.Fatalf("Content-Type %q: %v", mt, err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	if _, err := mr.NextPart(); err != nil { // the text part
		t.Fatal(err)
	}
	att, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if att.FileName() != "Dune.epub" {
		t.Errorf("filename = %q", att.FileName())
	}
	if ct := att.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/epub+zip") {
		t.Errorf("attachment type = %q", ct)
	}
	b64, err := io.ReadAll(att)
	if err != nil {
		t.Fatal(err)
	}
	got, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(b64)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Error("attachment did not round trip")
	}
}

func TestConfigReady(t *testing.T) {
	good := Config{Host: "smtp.gmail.com", Port: 587, Username: "a@gmail.com", Password: "p", From: "a@gmail.com"}
	if ok, why := good.Ready(); !ok {
		t.Fatalf("complete config not ready: %s", why)
	}
	for name, c := range map[string]Config{
		"no host":     {Port: 587, From: "a@gmail.com"},
		"no port":     {Host: "h", From: "a@gmail.com"},
		"no from":     {Host: "h", Port: 587},
		"no password": {Host: "h", Port: 587, From: "a@gmail.com", Username: "a@gmail.com"},
	} {
		if ok, _ := c.Ready(); ok {
			t.Errorf("%s: Ready() = true", name)
		}
	}
}
