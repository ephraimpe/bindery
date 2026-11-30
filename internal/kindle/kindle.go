// Package kindle emails library books to their readers' Kindles through
// Amazon's Send to Kindle email service (kindle fork, K2/K3).
//
// Amazon accepts a document emailed to an account's @kindle.com address from
// a sender the account has approved, and converts EPUB, PDF, DOCX and a few
// other formats on the way. MOBI and AZW3 are refused by the service, so they
// are never sent. Sending goes through the SMTP account the admin configured
// (for example a Gmail account with an app password).
package kindle

import (
	"errors"
	"fmt"
	"net/mail"
	"path/filepath"
	"strings"
)

// MaxFileBytes is the largest file sent. Gmail refuses a message over 25 MB,
// and base64 makes an attachment about a third larger, so 18 MB of file is
// the most that still fits with headers to spare.
const MaxFileBytes = 18 << 20

// kindleDomains are the domains of Amazon's Send to Kindle inboxes.
// free.kindle.com is the older Wi-Fi only variant some accounts still have.
var kindleDomains = map[string]bool{
	"kindle.com":      true,
	"free.kindle.com": true,
}

// Address errors.
var (
	ErrInvalidAddress = errors.New("not a valid email address")
	ErrNotKindle      = errors.New("not a Send to Kindle address (it should end in @kindle.com)")
)

// NormalizeAddress checks s is one bare email address and returns it trimmed
// with its domain lower cased. A display name ("Ann <a@kindle.com>"), a list
// and anything carrying a line break are refused, so the value can never add
// a header or a second recipient to a message.
func NormalizeAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 || strings.ContainsAny(s, "\r\n<>,;\"") {
		return "", ErrInvalidAddress
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return "", ErrInvalidAddress
	}
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return "", ErrInvalidAddress
	}
	local, domain := s[:at], strings.ToLower(s[at+1:])
	if !strings.Contains(domain, ".") {
		return "", ErrInvalidAddress
	}
	return local + "@" + domain, nil
}

// IsKindleAddress reports whether a normalized address is a Send to Kindle
// inbox.
func IsKindleAddress(addr string) bool {
	at := strings.LastIndexByte(addr, '@')
	return at > 0 && kindleDomains[strings.ToLower(addr[at+1:])]
}

// NormalizeKindleAddress is NormalizeAddress that also requires a Send to
// Kindle domain. It is the rule for an account setting its own address.
func NormalizeKindleAddress(s string) (string, error) {
	addr, err := NormalizeAddress(s)
	if err != nil {
		return "", err
	}
	if !IsKindleAddress(addr) {
		return "", ErrNotKindle
	}
	return addr, nil
}

// sendable lists the extensions Send to Kindle accepts that a library holds,
// best first: EPUB converts to a native Kindle book, PDF and DOCX arrive as
// documents.
var sendable = []string{".epub", ".pdf", ".docx", ".doc", ".rtf", ".txt", ".htm", ".html"}

// refused names formats the service rejects, for the log line that explains
// why nothing went.
var refused = map[string]bool{".mobi": true, ".azw": true, ".azw3": true, ".azw4": true, ".prc": true, ".kfx": true}

// PickFile chooses the file to send from a book's ebook files: the first of
// the best accepted format. When none is acceptable it returns "" and a
// sentence saying why.
func PickFile(paths []string) (string, string) {
	if len(paths) == 0 {
		return "", "the book has no ebook file"
	}
	for _, ext := range sendable {
		for _, p := range paths {
			if strings.EqualFold(filepath.Ext(p), ext) {
				return p, ""
			}
		}
	}
	var seen []string
	for _, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		if refused[ext] {
			seen = append(seen, strings.TrimPrefix(ext, "."))
		}
	}
	if len(seen) > 0 {
		return "", fmt.Sprintf("Send to Kindle does not accept %s files; add an EPUB or PDF edition", strings.ToUpper(strings.Join(seen, ", ")))
	}
	return "", "no file in a format Send to Kindle accepts (EPUB, PDF or DOCX)"
}

// ContentType is the MIME type sent for a file.
func ContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".epub":
		return "application/epub+zip"
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".doc":
		return "application/msword"
	case ".rtf":
		return "application/rtf"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".htm", ".html":
		return "text/html; charset=utf-8"
	}
	return "application/octet-stream"
}
