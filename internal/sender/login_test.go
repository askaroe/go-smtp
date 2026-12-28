package sender

import (
	"net/smtp"
	"testing"
)

func TestLoginAuth(t *testing.T) {
	auth := LoginAuth("robot@example.com", "example-pass")

	if _, _, err := auth.Start(&smtp.ServerInfo{TLS: false}); err == nil {
		t.Error("credentials must not be sent without TLS")
	}
	if mech, _, err := auth.Start(&smtp.ServerInfo{TLS: true}); err != nil || mech != "LOGIN" {
		t.Errorf("Start = %q, %v", mech, err)
	}

	for challenge, want := range map[string]string{"Username:": "robot@example.com", "Password:": "example-pass"} {
		if got, err := auth.Next([]byte(challenge), true); err != nil || string(got) != want {
			t.Errorf("Next(%q) = %q, %v", challenge, got, err)
		}
	}
	if _, err := auth.Next([]byte("Token:"), true); err == nil {
		t.Error("unknown challenge should fail")
	}
	if got, err := auth.Next(nil, false); err != nil || got != nil {
		t.Errorf("final step = %q, %v", got, err)
	}
}
