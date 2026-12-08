// Package config loads controller settings from flags and environment.
package config

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
)

type Config struct {
	Addr       string // listen address, e.g. :7800
	DataDir    string // SQLite DB, TLS cert and secret key live here
	TLS        bool   // serve HTTPS with a self-signed cert when no cert is given
	CertFile   string
	KeyFile    string
	UpdateRepo string // GitHub "owner/repo" used by the self-updater
	PublicURL  string // URL agents use to reach the controller (optional)
	DevCORS    string // Vite dev origin allowed for WebSocket during development
	TrustProxy bool   // honour X-Forwarded-For (only behind a trusted reverse proxy)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

// Load parses flags (args) with KITEPANEL_* environment variables as defaults.
func Load(args []string) (*Config, error) {
	c := &Config{}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.StringVar(&c.Addr, "addr", env("KITEPANEL_ADDR", ":7800"), "listen address")
	fs.StringVar(&c.DataDir, "data", env("KITEPANEL_DATA", "/var/lib/kitepanel"), "data directory")
	fs.BoolVar(&c.TLS, "tls", envBool("KITEPANEL_TLS", true), "serve HTTPS")
	fs.StringVar(&c.CertFile, "cert", env("KITEPANEL_CERT", ""), "TLS certificate file")
	fs.StringVar(&c.KeyFile, "key", env("KITEPANEL_KEY", ""), "TLS key file")
	fs.StringVar(&c.UpdateRepo, "update-repo", env("KITEPANEL_UPDATE_REPO", "Kovra-Labs/kitepanel"), "GitHub repo for updates")
	fs.StringVar(&c.PublicURL, "public-url", env("KITEPANEL_PUBLIC_URL", ""), "public controller URL for agents")
	fs.StringVar(&c.DevCORS, "dev-origin", env("KITEPANEL_DEV_ORIGIN", ""), "allowed dev origin (development only)")
	fs.BoolVar(&c.TrustProxy, "trust-proxy", envBool("KITEPANEL_TRUST_PROXY", false), "trust X-Forwarded-For")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return nil, err
	}
	c.DataDir = abs
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return nil, err
	}
	return c, nil
}
