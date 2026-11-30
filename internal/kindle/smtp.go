package kindle

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Config is the outgoing mail account.
type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// Ready reports whether the account is complete enough to send, and if not,
// what is missing.
func (c Config) Ready() (bool, string) {
	switch {
	case strings.TrimSpace(c.Host) == "":
		return false, "no SMTP host is set"
	case c.Port <= 0 || c.Port > 65535:
		return false, "the SMTP port is not set"
	case strings.TrimSpace(c.From) == "":
		return false, "no sender address is set"
	case c.Username != "" && c.Password == "":
		return false, "no SMTP password is set"
	}
	return true, ""
}

// Message is one email with one attachment.
type Message struct {
	To       string
	Subject  string
	Body     string
	Filename string
	// ContentType of the attachment.
	ContentType string
	Data        []byte
}

// Sender delivers a message. SMTPSender is the real one; tests use fakes.
type Sender interface {
	Send(ctx context.Context, cfg Config, msg Message) error
}

// SMTPSender sends over SMTP. Port 465 speaks TLS from the first byte; any
// other port must offer STARTTLS, and the connection is refused without it so
// the password never crosses the network in the clear.
type SMTPSender struct {
	// Timeout bounds a whole send. Zero means two minutes.
	Timeout time.Duration
}

// Send implements Sender.
func (s SMTPSender) Send(ctx context.Context, cfg Config, msg Message) error {
	if ok, why := cfg.Ready(); !ok {
		return errors.New(why)
	}
	from, err := NormalizeAddress(cfg.From)
	if err != nil {
		return fmt.Errorf("sender address: %w", err)
	}
	to, err := NormalizeAddress(msg.To)
	if err != nil {
		return fmt.Errorf("recipient address: %w", err)
	}
	raw, err := BuildMessage(from, to, msg, time.Now())
	if err != nil {
		return err
	}

	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	host := strings.TrimSpace(cfg.Host)
	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{}
	var conn net.Conn
	if cfg.Port == 465 {
		td := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		conn, err = td.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	// Closing the connection when ctx ends unblocks a stalled exchange.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	c, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp greeting: %w", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("localhost"); err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}
	if cfg.Port != 465 {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server does not offer STARTTLS; refusing to send the password unencrypted")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, host)); err != nil {
			return fmt.Errorf("smtp login: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("smtp sender: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp recipient: %w", err)
	}
	wc, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := wc.Write(raw); err != nil {
		_ = wc.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	_ = c.Quit()
	return nil
}

// headerSafe strips control characters, so a title can never start a new
// header line.
func headerSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// AttachmentName is a filename for the attachment: the book title with the
// file's extension, limited to characters every mail client keeps.
func AttachmentName(title, path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	var b strings.Builder
	for _, r := range headerSafe(title) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' || r == '\'' || r == '(' || r == ')':
			b.WriteRune(r)
		}
	}
	name := strings.Join(strings.Fields(b.String()), " ")
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	if name == "" {
		name = "book"
	}
	return name + ext
}

// BuildMessage renders the message as RFC 5322 text with the attachment
// base64 encoded in 76 column lines.
func BuildMessage(from, to string, msg Message, now time.Time) ([]byte, error) {
	var rb [12]byte
	if _, err := rand.Read(rb[:]); err != nil {
		return nil, err
	}
	boundary := "bindery-" + hex.EncodeToString(rb[:])
	subject := strings.TrimSpace(headerSafe(msg.Subject))
	if subject == "" {
		subject = "Book"
	}
	filename := msg.Filename
	if filename == "" {
		filename = "book"
	}
	ctype := msg.ContentType
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	mediaType, params, err := mime.ParseMediaType(ctype)
	if err != nil {
		mediaType, params = "application/octet-stream", nil
	}
	if params == nil {
		params = map[string]string{}
	}
	params["name"] = filename

	var b bytes.Buffer
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\r\n", a...) }
	w("From: %s", from)
	w("To: %s", to)
	w("Subject: %s", mime.QEncoding.Encode("utf-8", subject))
	w("Date: %s", now.UTC().Format(time.RFC1123Z))
	w("Message-ID: <%s@bindery>", hex.EncodeToString(rb[:]))
	w("MIME-Version: 1.0")
	w("Content-Type: multipart/mixed; boundary=%q", boundary)
	w("")
	w("--%s", boundary)
	w("Content-Type: text/plain; charset=utf-8")
	w("Content-Transfer-Encoding: 8bit")
	w("")
	// No dot stuffing here: the SMTP DATA writer (textproto.DotWriter) does
	// it, and doing it twice would add a dot the reader keeps.
	body := strings.ReplaceAll(msg.Body, "\r\n", "\n")
	for _, line := range strings.Split(body, "\n") {
		w("%s", line)
	}
	w("--%s", boundary)
	attType := mime.FormatMediaType(mediaType, params)
	if attType == "" {
		attType = "application/octet-stream"
	}
	w("Content-Type: %s", attType)
	w("Content-Transfer-Encoding: base64")
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	if disp == "" {
		disp = "attachment"
	}
	w("Content-Disposition: %s", disp)
	w("")
	enc := base64.StdEncoding.EncodeToString(msg.Data)
	for len(enc) > 76 {
		w("%s", enc[:76])
		enc = enc[76:]
	}
	if enc != "" {
		w("%s", enc)
	}
	w("--%s--", boundary)
	return b.Bytes(), nil
}
