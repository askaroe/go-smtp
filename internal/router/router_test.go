package router

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/askaroe/go-smtp/internal/handlers"
	"github.com/askaroe/go-smtp/internal/sender"
	"github.com/askaroe/go-smtp/pkg/utils"
	"github.com/gin-gonic/gin"
)

type fakeSender struct {
	got *sender.Message
	err error
}

func (f *fakeSender) Send(_ context.Context, m *sender.Message) error {
	f.got = m
	return f.err
}

func serve(f *fakeSender, req *http.Request) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	logger := utils.NewLogger("test")
	logger.SetOutput(io.Discard)
	w := httptest.NewRecorder()
	NewRouter(handlers.NewHandler(f, logger)).ServeHTTP(w, req)
	return w
}

func jsonRequest(body string) *http.Request {
	req := httptest.NewRequest("POST", "/api/v1/send-email", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func formRequest(t *testing.T, message string, file []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if message != "" {
		if err := form.WriteField("json", message); err != nil {
			t.Fatal(err)
		}
	}
	if file != nil {
		part, err := form.CreateFormFile("file", "report.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/v1/send-email-with-file", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestHealth(t *testing.T) {
	if w := serve(&fakeSender{}, httptest.NewRequest("GET", "/health", nil)); w.Code != http.StatusOK {
		t.Errorf("status = %d", w.Code)
	}
}

func TestSendEmail(t *testing.T) {
	f := &fakeSender{}
	w := serve(f, jsonRequest(`{"to":["a@example.com"],"cc":["b@example.com"],"subject":"Hi","text":"hello","html":"<p>hello</p>"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	m := f.got
	if len(m.To) != 1 || m.To[0] != "a@example.com" || len(m.Cc) != 1 || m.Subject != "Hi" || m.Text != "hello" || m.HTML != "<p>hello</p>" {
		t.Errorf("message = %+v", m)
	}
}

func TestSendEmailErrors(t *testing.T) {
	f := &fakeSender{}
	if w := serve(f, jsonRequest(`{`)); w.Code != http.StatusBadRequest || f.got != nil {
		t.Errorf("malformed JSON: status %d, sent %+v", w.Code, f.got)
	}
	if w := serve(&fakeSender{err: errors.New("refused")}, jsonRequest(`{}`)); w.Code != http.StatusInternalServerError {
		t.Errorf("sender failure: status %d", w.Code)
	}
}

func TestSendEmailWithFile(t *testing.T) {
	const message = `{"to":["a@example.com"],"subject":"Hi","text":"hello"}`

	f := &fakeSender{}
	if w := serve(f, formRequest(t, message, []byte("file body"))); w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if f.got.Subject != "Hi" || len(f.got.Attachments) != 1 {
		t.Fatalf("message = %+v", f.got)
	}
	if a := f.got.Attachments[0]; a.Filename != "report.txt" || a.ContentType != "application/octet-stream" || string(a.Data) != "file body" {
		t.Errorf("attachment = %+v", a)
	}

	for name, req := range map[string]*http.Request{
		"no file":        formRequest(t, message, nil),
		"no message":     formRequest(t, "", []byte("x")),
		"malformed JSON": formRequest(t, "{", []byte("x")),
	} {
		f := &fakeSender{}
		if w := serve(f, req); w.Code != http.StatusBadRequest || f.got != nil {
			t.Errorf("%s: status %d, sent %+v", name, w.Code, f.got)
		}
	}
	if w := serve(&fakeSender{err: errors.New("refused")}, formRequest(t, message, []byte("x"))); w.Code != http.StatusInternalServerError {
		t.Errorf("sender failure: status %d", w.Code)
	}
}
