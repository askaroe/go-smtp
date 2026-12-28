package sender

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

type part struct {
	contentType, disposition, body string
}

// build renders msg and parses it back with the standard library, the way a mail client would.
func build(t *testing.T, msg *Message) (mail.Header, []part) {
	t.Helper()
	raw, err := buildMIMEMessage(&mail.Address{Address: "robot@example.com"}, msg)
	if err != nil {
		t.Fatalf("buildMIMEMessage: %v", err)
	}
	parsed, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("message does not parse: %v\n%s", err, raw)
	}
	return parsed.Header, readParts(t, parsed.Header.Get("Content-Type"), "", "", parsed.Body)
}

// readParts flattens nested multiparts and decodes base64 bodies.
func readParts(t *testing.T, contentType, encoding, disposition string, body io.Reader) []part {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("content type %q: %v", contentType, err)
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		if encoding == "base64" {
			body = base64.NewDecoder(base64.StdEncoding, body)
		}
		b, err := io.ReadAll(body)
		if err != nil {
			t.Fatalf("read %s: %v", mediaType, err)
		}
		return []part{{mediaType, disposition, string(b)}}
	}
	var parts []part
	r := multipart.NewReader(body, params["boundary"])
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return parts
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		parts = append(parts, readParts(t, p.Header.Get("Content-Type"),
			p.Header.Get("Content-Transfer-Encoding"), p.Header.Get("Content-Disposition"), p)...)
	}
}

func TestBuildMessageBodies(t *testing.T) {
	file := Attachment{Filename: "report.bin", ContentType: "application/pdf", Data: []byte(strings.Repeat("\x00\xff", 200))}

	tests := []struct {
		name  string
		msg   Message
		outer string
		want  []string // media types, in order
	}{
		{"text", Message{Text: "hello"}, "text/plain", []string{"text/plain"}},
		{"HTML", Message{HTML: "<p>hello</p>"}, "text/html", []string{"text/html"}},
		{"text and HTML", Message{Text: "hello", HTML: "<p>hello</p>"}, "multipart/alternative", []string{"text/plain", "text/html"}},
		{"text and file", Message{Text: "hello", Attachments: []Attachment{file}}, "multipart/mixed", []string{"text/plain", "application/pdf"}},
		{"HTML and file", Message{HTML: "<p>hello</p>", Attachments: []Attachment{file}}, "multipart/mixed", []string{"text/html", "application/pdf"}},
		{"text, HTML and file", Message{Text: "hello", HTML: "<p>hello</p>", Attachments: []Attachment{file}}, "multipart/mixed",
			[]string{"text/plain", "text/html", "application/pdf"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			header, parts := build(t, &tt.msg)
			if outer, _, _ := mime.ParseMediaType(header.Get("Content-Type")); outer != tt.outer {
				t.Errorf("outer type = %s, want %s", outer, tt.outer)
			}
			if len(parts) != len(tt.want) {
				t.Fatalf("got %d parts, want %d: %+v", len(parts), len(tt.want), parts)
			}
			for i, p := range parts {
				if p.contentType != tt.want[i] {
					t.Errorf("part %d is %s, want %s", i, p.contentType, tt.want[i])
				}
				switch p.contentType {
				case "text/plain":
					if strings.TrimSpace(p.body) != "hello" {
						t.Errorf("text = %q", p.body)
					}
				case "text/html":
					if strings.TrimSpace(p.body) != "<p>hello</p>" {
						t.Errorf("HTML = %q", p.body)
					}
				case "application/pdf":
					if p.body != string(file.Data) {
						t.Errorf("attachment changed: %d bytes, want %d", len(p.body), len(file.Data))
					}
					if p.disposition != `attachment; filename="report.bin"` {
						t.Errorf("disposition = %q", p.disposition)
					}
				}
			}
		})
	}
}

func TestBuildMessageHeaders(t *testing.T) {
	const subject = "Отчёт готов"
	header, _ := build(t, &Message{
		To:      []string{"a@example.com", "b@example.com"},
		Cc:      []string{"c@example.com"},
		Bcc:     []string{"hidden@example.com"},
		Subject: subject,
		Text:    "hello",
		Headers: map[string]string{"X-Campaign": "welcome", "X-Empty": ""},
	})

	for name, want := range map[string]string{
		"From": "<robot@example.com>", "To": "a@example.com, b@example.com", "Cc": "c@example.com",
		"X-Campaign": "welcome", "Mime-Version": "1.0",
	} {
		if got := header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got, err := new(mime.WordDecoder).DecodeHeader(header.Get("Subject")); err != nil || got != subject {
		t.Errorf("Subject decodes to %q, %v", got, err)
	}
	if _, ok := header["X-Empty"]; ok {
		t.Error("empty header should be left out")
	}
	for name, values := range header {
		if strings.Contains(strings.Join(values, " "), "hidden@example.com") {
			t.Errorf("Bcc recipient is visible in %s", name)
		}
	}
}

func TestBuildMessageAttachmentDefaults(t *testing.T) {
	_, parts := build(t, &Message{Text: "hello", Attachments: []Attachment{
		{Data: []byte("x")},
		{Filename: "empty.txt"}, // no data, so it is skipped
	}})
	if len(parts) != 2 {
		t.Fatalf("got %d parts, want the text and one attachment", len(parts))
	}
	if parts[1].contentType != "application/octet-stream" || parts[1].disposition != `attachment; filename="attachment"` {
		t.Errorf("attachment = %+v", parts[1])
	}
}

func TestBuildMessageNeedsBody(t *testing.T) {
	for name, msg := range map[string]*Message{
		"nothing":         {},
		"only whitespace": {Text: " \n"},
		"only a file":     {Attachments: []Attachment{{Data: []byte("x")}}},
	} {
		if _, err := buildMIMEMessage(&mail.Address{Address: "robot@example.com"}, msg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
