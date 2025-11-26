package config

import (
	"encoding/json"
	"os"
	"time"
)

type Config struct {
	Host string `json:"host" envconfig:"host"`
	Port string `json:"port" envconfig:"port"`
	SmtpConfig
}

type SmtpConfig struct {
	SmtpHost string        `json:"smtp_host"` // e.g. "smtp.office365.com"
	SmtpPort string        `json:"smtp_port"` // e.g. "587"
	Username string        `json:"username"`  // e.g. "your_email@kbtu.kz"
	Password string        `json:"password"`  // mailbox password (or app password)
	From     string        `json:"from"`      // default From address (optional; falls back to Username)
	Timeout  time.Duration `json:"timeout"`   // dial timeout, e.g. 5 * time.Second
}

func getConfigsFromJSON() (*Config, error) {
	var filePath string
	if os.Getenv("config") == "" {
		pwd, err := os.Getwd()
		if err != nil {
			return &Config{}, err
		}
		filePath = pwd + "/config/config.json"
	} else {
		filePath = os.Getenv("config")
	}

	b, err := os.ReadFile(filePath)
	if err != nil {
		return &Config{}, err
	}

	// Strip UTF-8 BOM if present
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		b = b[3:]
	}

	var config Config
	if err := json.Unmarshal(b, &config); err != nil {
		return &Config{}, err
	}

	return &config, nil
}

func GetConfig() (*Config, error) {
	return getConfigsFromJSON()
}
