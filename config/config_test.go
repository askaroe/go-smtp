package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGetConfigReadsFileFromEnv(t *testing.T) {
	const content = `{"port":"8080","smtp_host":"smtp.example.com","smtp_port":"587","timeout":5000000000}`
	for name, prefix := range map[string]string{"plain": "", "with byte order mark": "\xEF\xBB\xBF"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(prefix+content), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("config", path)

			cfg, err := GetConfig()
			if err != nil {
				t.Fatalf("GetConfig: %v", err)
			}
			if cfg.Port != "8080" || cfg.SmtpHost != "smtp.example.com" || cfg.SmtpPort != "587" || cfg.Timeout != 5*time.Second {
				t.Errorf("cfg = %+v", cfg)
			}
		})
	}
}

func TestGetConfigErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{bad, filepath.Join(t.TempDir(), "missing.json")} {
		t.Setenv("config", path)
		if _, err := GetConfig(); err == nil {
			t.Errorf("%s: expected an error", filepath.Base(path))
		}
	}
}
