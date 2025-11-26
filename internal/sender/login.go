package sender

import (
	"fmt"
	"net/smtp"
	"strings"
)

// loginAuth implements the LOGIN auth mechanism for SMTP (used by Office 365 in some configs).
type loginAuth struct {
	username, password string
}

func LoginAuth(username, password string) smtp.Auth {
	return &loginAuth{username, password}
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	// Require TLS, otherwise we’d be sending creds in clear text:
	if !server.TLS {
		return "", nil, fmt.Errorf("unencrypted connection")
	}

	// "LOGIN" is the mechanism name we want
	return "LOGIN", []byte{}, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}

	s := strings.ToLower(string(fromServer))
	switch {
	case strings.Contains(s, "username"):
		// respond with username
		return []byte(a.username), nil
	case strings.Contains(s, "password"):
		// respond with password
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unknown server challenge: %s", fromServer)
	}
}
