package sender

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/askaroe/go-smtp/config"
)

// fakeSMTP is a minimal SMTP server that serves one connection and records what it receives.
type fakeSMTP struct {
	extensions []string // offered in the EHLO reply, such as STARTTLS
	rejectRcpt string   // recipient to refuse
	cert       *tls.Certificate

	commands []string
	data     string
	done     chan struct{} // closed when the connection ends
}

func (f *fakeSMTP) start(t *testing.T) (host, port string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		f.serve(conn)
	}()
	host, port, _ = net.SplitHostPort(ln.Addr().String())
	return host, port
}

func (f *fakeSMTP) serve(conn net.Conn) {
	r := bufio.NewReader(conn)
	fmt.Fprint(conn, "220 test ESMTP\r\n")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		f.commands = append(f.commands, line)
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch {
		case verb == "EHLO":
			fmt.Fprint(conn, "250-test\r\n")
			for _, e := range f.extensions {
				fmt.Fprintf(conn, "250-%s\r\n", e)
			}
			fmt.Fprint(conn, "250 OK\r\n")
		case verb == "STARTTLS":
			fmt.Fprint(conn, "220 ready\r\n")
			_ = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*f.cert}}).Handshake()
			return
		case verb == "RCPT" && f.rejectRcpt != "" && strings.Contains(line, f.rejectRcpt):
			fmt.Fprint(conn, "550 no such user\r\n")
		case verb == "DATA":
			fmt.Fprint(conn, "354 go ahead\r\n")
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				f.data += l
			}
			fmt.Fprint(conn, "250 queued\r\n")
		case verb == "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "250 OK\r\n")
		}
	}
}

func (f *fakeSMTP) received(prefix string) int {
	n := 0
	for _, c := range f.commands {
		if strings.HasPrefix(strings.ToUpper(c), prefix) {
			n++
		}
	}
	return n
}

func newTestSender(t *testing.T, host, port string) Sender {
	t.Helper()
	s, err := NewSMTPSender(&config.Config{
		SmtpConfig: config.SmtpConfig{
			SmtpHost: host, SmtpPort: port,
			Username: "robot@example.com", Password: "example-pass", Timeout: 2 * time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The fake server offers neither STARTTLS nor AUTH, so this covers the envelope and the
// message. The sender only trusts system certificates, so TLS login needs a real server.
func TestSendDeliversToEveryRecipient(t *testing.T) {
	srv := &fakeSMTP{}
	host, port := srv.start(t)

	err := newTestSender(t, host, port).Send(context.Background(), &Message{
		To: []string{"a@example.com"}, Cc: []string{"b@example.com"}, Bcc: []string{"c@example.com"},
		Subject: "Hi", Text: "hello\n.\nafter a lone dot",
	})
	<-srv.done
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !strings.HasPrefix(srv.commands[1], "MAIL FROM:<robot@example.com>") {
		t.Errorf("sender = %q", srv.commands[1])
	}
	for _, rcpt := range []string{"a", "b", "c"} {
		if srv.received(strings.ToUpper("RCPT TO:<"+rcpt+"@example.com>")) != 1 {
			t.Errorf("%s@example.com missing from %q", rcpt, srv.commands)
		}
	}
	if !strings.Contains(srv.data, "Subject: Hi\r\n") || !strings.Contains(srv.data, "after a lone dot") {
		t.Errorf("message = %q", srv.data)
	}
	if strings.Contains(srv.data, "c@example.com") {
		t.Error("Bcc recipient is visible in the message")
	}
}

func TestSendRefusesPasswordWithoutTLS(t *testing.T) {
	srv := &fakeSMTP{extensions: []string{"AUTH LOGIN"}}
	host, port := srv.start(t)

	err := newTestSender(t, host, port).Send(context.Background(), &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "hello"})
	<-srv.done
	if err == nil || !strings.Contains(err.Error(), "smtp auth") {
		t.Errorf("err = %v, want an auth error", err)
	}
	if srv.received("AUTH") != 0 || srv.received("MAIL") != 0 {
		t.Errorf("client carried on: %q", srv.commands)
	}
}

func TestSendRejectsUntrustedCertificate(t *testing.T) {
	https := httptest.NewTLSServer(nil) // only used for its self-signed certificate
	cert := https.TLS.Certificates[0]
	https.Close()

	srv := &fakeSMTP{extensions: []string{"STARTTLS", "AUTH LOGIN"}, cert: &cert}
	host, port := srv.start(t)

	err := newTestSender(t, host, port).Send(context.Background(), &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "hello"})
	<-srv.done
	if err == nil || !strings.Contains(err.Error(), "smtp starttls") {
		t.Errorf("err = %v, want a STARTTLS error", err)
	}
}

func TestSendStopsWhenRecipientIsRefused(t *testing.T) {
	srv := &fakeSMTP{rejectRcpt: "nobody@example.com"}
	host, port := srv.start(t)

	err := newTestSender(t, host, port).Send(context.Background(), &Message{
		To: []string{"a@example.com", "nobody@example.com"}, Subject: "Hi", Text: "hello",
	})
	<-srv.done
	if err == nil || !strings.Contains(err.Error(), "nobody@example.com") {
		t.Errorf("err = %v, want it to name the refused recipient", err)
	}
	if srv.received("DATA") != 0 {
		t.Error("message was sent anyway")
	}
}

func TestSendValidatesBeforeConnecting(t *testing.T) {
	s := newTestSender(t, "127.0.0.1", "1") // nothing listens here
	for name, msg := range map[string]*Message{
		"nil message":   nil,
		"no recipients": {Subject: "Hi", Text: "hello"},
		"no subject":    {To: []string{"a@example.com"}, Text: "hello"},
		"no body":       {To: []string{"a@example.com"}, Subject: "Hi"},
	} {
		err := s.Send(context.Background(), msg)
		if err == nil || strings.Contains(err.Error(), "smtp dial") {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
}

func TestSendHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := newTestSender(t, "127.0.0.1", "1").Send(ctx, &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "hello"})
	if err == nil || !strings.Contains(err.Error(), "smtp dial") {
		t.Errorf("err = %v, want a dial error", err)
	}
}

func TestNewSMTPSender(t *testing.T) {
	valid := config.SmtpConfig{SmtpHost: "smtp.example.com", SmtpPort: "587", Username: "u", Password: "p"}

	cfg := &config.Config{SmtpConfig: valid}
	if _, err := NewSMTPSender(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("default timeout = %v, want 5s", cfg.Timeout)
	}

	for name, clear := range map[string]func(*config.SmtpConfig){
		"smtp_host": func(c *config.SmtpConfig) { c.SmtpHost = "" },
		"smtp_port": func(c *config.SmtpConfig) { c.SmtpPort = "" },
		"username":  func(c *config.SmtpConfig) { c.Username = "" },
		"password":  func(c *config.SmtpConfig) { c.Password = "" },
	} {
		c := valid
		clear(&c)
		if _, err := NewSMTPSender(&config.Config{Host: "localhost", Port: "8080", SmtpConfig: c}); err == nil {
			t.Errorf("missing %s should fail", name)
		}
	}
}

func TestSendRefusesLineBreaksInHeaders(t *testing.T) {
	const bad = "x\r\nReply-To: other@example.com"
	valid := func() *Message {
		return &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "two\r\nlines are fine here"}
	}
	s := newTestSender(t, "127.0.0.1", "1") // nothing listens here

	for name, change := range map[string]func(*Message){
		"subject":         func(m *Message) { m.Subject = bad },
		"bare line feed":  func(m *Message) { m.Subject = "x\nReply-To: other@example.com" },
		"To":              func(m *Message) { m.To = []string{bad} },
		"Cc":              func(m *Message) { m.Cc = []string{bad} },
		"header name":     func(m *Message) { m.Headers = map[string]string{bad: "v"} },
		"header value":    func(m *Message) { m.Headers = map[string]string{"X-Test": bad} },
		"attachment name": func(m *Message) { m.Attachments = []Attachment{{Filename: bad, Data: []byte("x")}} },
		"attachment type": func(m *Message) { m.Attachments = []Attachment{{ContentType: bad, Data: []byte("x")}} },
	} {
		msg := valid()
		change(msg)
		if err := s.Send(context.Background(), msg); err == nil || !strings.Contains(err.Error(), "line breaks") {
			t.Errorf("%s: err = %v, want it refused", name, err)
		}
	}
	if err := s.Send(context.Background(), valid()); err == nil || !strings.Contains(err.Error(), "smtp dial") {
		t.Errorf("line breaks in the body should be allowed: %v", err)
	}
}

func TestSendDoesNotWaitForeverForSilentServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // connects, but never says anything
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	msg := &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "hello"}

	send := func(t *testing.T, ctx context.Context, replyTimeout time.Duration) {
		t.Helper()
		s := newTestSender(t, host, port).(*sender)
		s.replyTimeout = replyTimeout
		done := make(chan error, 1)
		go func() { done <- s.Send(ctx, msg) }()
		select {
		case err := <-done:
			if err == nil {
				t.Error("expected an error")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("still waiting for the server")
		}
	}

	t.Run("reply timeout", func(t *testing.T) {
		send(t, context.Background(), 50*time.Millisecond)
	})
	t.Run("caller gives up", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		send(t, ctx, time.Minute)
	})
}

func TestFromAddress(t *testing.T) {
	tests := []struct {
		name, from, envelope, header string
	}{
		{"falls back to username", "", "robot@example.com", "<robot@example.com>"},
		{"from setting", "Reports <reports@example.com>", "reports@example.com", `"Reports" <reports@example.com>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := &fakeSMTP{}
			host, port := srv.start(t)
			s := newTestSender(t, host, port).(*sender)
			s.cfg.From = tt.from

			err := s.Send(context.Background(), &Message{To: []string{"a@example.com"}, Subject: "Hi", Text: "hello"})
			<-srv.done
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if !strings.HasPrefix(srv.commands[1], "MAIL FROM:<"+tt.envelope+">") {
				t.Errorf("envelope sender = %q", srv.commands[1])
			}
			if !strings.Contains(srv.data, "From: "+tt.header+"\r\n") {
				t.Errorf("message = %q, want From: %s", srv.data, tt.header)
			}
		})
	}
}
