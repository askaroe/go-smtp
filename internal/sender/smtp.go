package sender

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/askaroe/go-smtp/config"
)

// Sender defines interface for sending emails (useful for mocking in tests).
type Sender interface {
	Send(ctx context.Context, msg *Message) error
}

// Sender is an implementation of Sender using SMTP with STARTTLS.
type sender struct {
	cfg *config.Config
	// replyTimeout limits each wait for the server. It is longer than the dial
	// timeout because servers may scan a message before they accept it.
	replyTimeout time.Duration
}

// timeoutConn gives every read and write its own deadline, so a large message
// can take as long as it needs while a silent server cannot block forever.
type timeoutConn struct {
	net.Conn
	timeout time.Duration
}

func (c timeoutConn) Read(b []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(b)
}

func (c timeoutConn) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

// NewSMTPSender creates a new SMTPSender with the given config.
func NewSMTPSender(cfg *config.Config) (Sender, error) {
	if cfg.SmtpHost == "" || cfg.SmtpPort == "" {
		return nil, fmt.Errorf("smtp host and port are required")
	}
	if cfg.Username == "" || cfg.Password == "" {
		return nil, fmt.Errorf("smtp username and password are required")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	return &sender{cfg: cfg, replyTimeout: time.Minute}, nil
}

// Send sends the email via SMTP with STARTTLS.
func (s *sender) Send(ctx context.Context, msg *Message) error {
	if msg == nil {
		return fmt.Errorf("msg is nil")
	}
	if len(msg.To) == 0 && len(msg.Cc) == 0 && len(msg.Bcc) == 0 {
		return fmt.Errorf("at least one recipient (To/Cc/Bcc) is required")
	}
	if msg.Subject == "" {
		return fmt.Errorf("subject is required")
	}

	fromAddr, err := s.resolveFromAddress(msg)
	if err != nil {
		return err
	}

	if err := checkLineBreaks(msg); err != nil {
		return err
	}

	// Build MIME message
	raw, err := buildMIMEMessage(fromAddr, msg)
	if err != nil {
		return err
	}

	// Collect all recipients
	rcpts := make([]string, 0, len(msg.To)+len(msg.Cc)+len(msg.Bcc))
	rcpts = append(rcpts, msg.To...)
	rcpts = append(rcpts, msg.Cc...)
	rcpts = append(rcpts, msg.Bcc...)

	// We use net.Dialer so we can respect context and timeout.
	dialer := &net.Dialer{
		Timeout:   s.cfg.Timeout,
		DualStack: false,
	}

	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.SmtpHost, s.cfg.SmtpPort))
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer conn.Close()

	// Stop waiting for the server when the caller gives up.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	client, err := smtp.NewClient(timeoutConn{conn, s.replyTimeout}, s.cfg.SmtpHost)
	if err != nil {
		return fmt.Errorf("smtp new client: %w", err)
	}
	defer client.Close()

	// Upgrade to TLS (STARTTLS)
	tlsConfig := &tls.Config{
		ServerName: s.cfg.SmtpHost,
	}
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err = client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}

	// Auth
	auth := LoginAuth(s.cfg.Username, s.cfg.Password)
	if ok, _ := client.Extension("AUTH"); ok {
		if err = client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}

	// MAIL FROM
	if err = client.Mail(fromAddr.Address); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}

	// RCPT TO
	for _, rcpt := range rcpts {
		if err = client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("smtp RCPT TO %s: %w", rcpt, err)
		}
	}

	// DATA
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err = w.Write(raw); err != nil {
		return fmt.Errorf("smtp write body: %w", err)
	}
	if err = w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}

	if err = client.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}

	return nil
}

// checkLineBreaks refuses line breaks in values that end up in a header.
// They would let a caller add headers of their own.
func checkLineBreaks(msg *Message) error {
	values := []string{msg.Subject}
	values = append(values, msg.To...)
	values = append(values, msg.Cc...)
	for k, v := range msg.Headers {
		values = append(values, k, v)
	}
	for _, att := range msg.Attachments {
		values = append(values, att.Filename, att.ContentType)
	}
	for _, v := range values {
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("line breaks are not allowed in %q", v)
		}
	}
	return nil
}

// resolveFromAddress determines the From address and validates it.
func (s *sender) resolveFromAddress(msg *Message) (*mail.Address, error) {
	from := s.cfg.From
	if from == "" {
		from = s.cfg.Username
	}

	addr, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("invalid from address: %w", err)
	}
	return addr, nil
}

// buildMIMEMessage builds full MIME email (headers + body + optional attachments).
// Supports:
//   - text only
//   - html only
//   - text + html (multipart/alternative)
//   - any of the above + attachments (multipart/mixed)
func buildMIMEMessage(from *mail.Address, msg *Message) ([]byte, error) {
	var buf bytes.Buffer

	// Basic headers
	writeHeader(&buf, "From", from.String())
	if len(msg.To) > 0 {
		writeHeader(&buf, "To", strings.Join(msg.To, ", "))
	}
	if len(msg.Cc) > 0 {
		writeHeader(&buf, "Cc", strings.Join(msg.Cc, ", "))
	}
	writeHeader(&buf, "Subject", encodeHeader(msg.Subject))
	writeHeader(&buf, "MIME-Version", "1.0")

	// Extra headers
	for k, v := range msg.Headers {
		writeHeader(&buf, k, v)
	}

	text := strings.TrimSpace(msg.Text)
	html := strings.TrimSpace(msg.HTML)
	hasAttachments := len(msg.Attachments) > 0

	// No attachments -> behave like before
	if !hasAttachments {
		switch {
		case text != "" && html != "":
			// multipart/alternative
			boundary := "altBoundary_1234567890"
			writeHeader(&buf, "Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
			buf.WriteString("\r\n")

			// Plain text part
			buf.WriteString("--" + boundary + "\r\n")
			buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
			buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
			buf.WriteString(text + "\r\n")

			// HTML part
			buf.WriteString("--" + boundary + "\r\n")
			buf.WriteString("Content-Type: text/html; charset=\"utf-8\"\r\n")
			buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
			buf.WriteString(html + "\r\n")

			// End boundary
			buf.WriteString("--" + boundary + "--\r\n")

		case html != "":
			// HTML only
			writeHeader(&buf, "Content-Type", `text/html; charset="utf-8"`)
			buf.WriteString("\r\n")
			buf.WriteString(html + "\r\n")

		case text != "":
			// Text only
			writeHeader(&buf, "Content-Type", `text/plain; charset="utf-8"`)
			buf.WriteString("\r\n")
			buf.WriteString(text + "\r\n")

		default:
			return nil, fmt.Errorf("either Text or HTML body must be provided")
		}

		return buf.Bytes(), nil
	}

	// With attachments -> multipart/mixed
	mixedBoundary := "mixedBoundary_1234567890"
	writeHeader(&buf, "Content-Type", `multipart/mixed; boundary="`+mixedBoundary+`"`)
	buf.WriteString("\r\n")

	// ---------- BODY PART (first part of multipart/mixed)

	buf.WriteString("--" + mixedBoundary + "\r\n")

	switch {
	case text != "" && html != "":
		// Nested multipart/alternative for body
		altBoundary := "altBoundary_1234567890"
		buf.WriteString(`Content-Type: multipart/alternative; boundary="` + altBoundary + `"` + "\r\n\r\n")

		// Plain text part
		buf.WriteString("--" + altBoundary + "\r\n")
		buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		buf.WriteString(text + "\r\n")

		// HTML part
		buf.WriteString("--" + altBoundary + "\r\n")
		buf.WriteString("Content-Type: text/html; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		buf.WriteString(html + "\r\n")

		// End alternative boundary
		buf.WriteString("--" + altBoundary + "--\r\n")

	case html != "":
		buf.WriteString("Content-Type: text/html; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		buf.WriteString(html + "\r\n")

	case text != "":
		buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: 7bit\r\n\r\n")
		buf.WriteString(text + "\r\n")

	default:
		// You might allow attachments-only emails, but usually body is required
		return nil, fmt.Errorf("either Text or HTML body must be provided when sending attachments")
	}

	// ---------- ATTACHMENTS PARTS

	for _, att := range msg.Attachments {
		if len(att.Data) == 0 {
			continue
		}

		filename := att.Filename
		if filename == "" {
			filename = "attachment"
		}
		contentType := att.ContentType
		if contentType == "" {
			contentType = "application/octet-stream"
		}

		buf.WriteString("--" + mixedBoundary + "\r\n")
		buf.WriteString(fmt.Sprintf("Content-Type: %s; name=\"%s\"\r\n", contentType, filename))
		buf.WriteString("Content-Transfer-Encoding: base64\r\n")
		buf.WriteString(fmt.Sprintf("Content-Disposition: attachment; filename=\"%s\"\r\n\r\n", filename))

		b64 := base64.StdEncoding.EncodeToString(att.Data)

		// Optional: wrap lines at 76 chars (RFC 2045) – here we keep it simple
		const maxLineLen = 76
		for len(b64) > maxLineLen {
			buf.WriteString(b64[:maxLineLen] + "\r\n")
			b64 = b64[maxLineLen:]
		}
		if len(b64) > 0 {
			buf.WriteString(b64 + "\r\n")
		}
	}

	// End of multipart/mixed
	buf.WriteString("--" + mixedBoundary + "--\r\n")

	return buf.Bytes(), nil
}

// writeHeader writes a single MIME header line.
func writeHeader(buf *bytes.Buffer, key, value string) {
	if value == "" {
		return
	}
	buf.WriteString(key)
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
}

// encodeHeader is a very simple Subject encoder (UTF-8).
// For most simple subjects this is fine. For complex unicode you'd want proper RFC 2047 encoding.
func encodeHeader(s string) string {
	// For simplicity: if ASCII only, return as-is.
	if isASCII(s) {
		return s
	}
	// Minimal UTF-8 encoded-word
	return fmt.Sprintf("=?UTF-8?B?%s?=", toBase64(s))
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}

func toBase64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}
