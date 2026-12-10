// Package agent is the root-side daemon running on each managed server.
package agent

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Config struct {
	URL         string `json:"url"`
	ServerID    FlexID `json:"server_id"`
	Secret      string `json:"secret"`
	Fingerprint string `json:"fingerprint"`
	// KeyPin pins the controller's public key, learned on a connection the fingerprint
	// verified; it keeps working when the controller reissues its certificate.
	KeyPin string `json:"key_pin,omitempty"`
	path   string
}

// FlexID reads a server id written as a number (agents enrolled before v0.6) or a UUID.
type FlexID string

func (f *FlexID) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*f = FlexID(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = FlexID(n.String())
	return nil
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{path: path}
	return c, json.Unmarshal(b, c)
}

func (c *Config) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(path, b, 0o600)
}

// OSInfo is parsed from /etc/os-release.
type OSInfo struct {
	ID, VersionID, Codename string
}

func ReadOSInfo() OSInfo {
	info := OSInfo{}
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return info
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			info.ID = v
		case "VERSION_ID":
			info.VersionID = v
		case "VERSION_CODENAME":
			info.Codename = v
		case "UBUNTU_CODENAME":
			if info.Codename == "" {
				info.Codename = v
			}
		}
	}
	return info
}

// Supported reports whether recipes target this distro.
func (o OSInfo) Supported() bool { return o.ID == "ubuntu" || o.ID == "debian" }

// DpkgArch maps GOARCH to Debian architecture names.
func DpkgArch() string {
	if runtime.GOARCH == "arm64" {
		return "arm64"
	}
	return "amd64"
}
