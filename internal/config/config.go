package config

import (
	"os"
	"strconv"
	"strings"
)

// Config holds runtime configuration for the Docking server, resolved from
// environment variables with CLI flag overrides applied on top.
type Config struct {
	Port       int
	Hostname   string
	DataDir    string
	StacksDir  string
	DockerHost string

	SSLKey  string
	SSLCert string

	EnableConsole   bool
	IsContainer     bool
	IsDev           bool
	CookieSecure    bool
	LogLevel        string
	WebAuthnRPID    string
	WebAuthnOrigins []string
	AgentToken      string
}

// Load reads configuration from environment variables.
func Load() *Config {
	cfg := &Config{
		Port:          envInt("DOCKING_PORT", 5002),
		Hostname:      os.Getenv("DOCKING_HOSTNAME"),
		DataDir:       envStr("DOCKING_DATA_DIR", "./data"),
		StacksDir:     envStr("DOCKING_STACKS_DIR", defaultStacksDir()),
		DockerHost:    os.Getenv("DOCKER_HOST"),
		SSLKey:        os.Getenv("DOCKING_SSL_KEY"),
		SSLCert:       os.Getenv("DOCKING_SSL_CERT"),
		EnableConsole: envBool("DOCKING_ENABLE_CONSOLE", false),
		IsContainer:   envBool("DOCKING_IS_CONTAINER", false),
		IsDev:         envBool("DOCKING_DEV", false) || strings.ToLower(os.Getenv("NODE_ENV")) == "development",
		CookieSecure:  envBool("DOCKING_COOKIE_SECURE", false),
		LogLevel:      envStr("DOCKING_LOG_LEVEL", "info"),
		WebAuthnRPID:  strings.TrimSpace(os.Getenv("DOCKING_WEBAUTHN_RPID")),
		AgentToken:    strings.TrimSpace(os.Getenv("DOCKING_AGENT_TOKEN")),
	}
	if raw := strings.TrimSpace(os.Getenv("DOCKING_WEBAUTHN_ORIGINS")); raw != "" {
		for _, o := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				cfg.WebAuthnOrigins = append(cfg.WebAuthnOrigins, trimmed)
			}
		}
	}
	return cfg
}

func envStr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return def
	}
}

func defaultStacksDir() string {
	if os.PathSeparator == '\\' {
		return "./stacks"
	}
	return "/opt/stacks"
}
