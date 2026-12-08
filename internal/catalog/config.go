package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Config describes the user-tunable settings of an app. Values are written to a dedicated
// override file owned by KitePanel, never into the package's own config files.
type Config struct {
	File    string   `json:"-"`
	Also    []string `json:"-"`     // extra copies (e.g. PHP CLI)
	Include string   `json:"-"`     // main file that must include File (redis)
	Format  string   `json:"-"`     // ini | cnf | nginx | pg | redis
	Test    []string `json:"-"`     // validation command, run before applying
	Apply   string   `json:"apply"` // reload | restart
	Fields  []Field  `json:"fields"`
}

type Field struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Help    string   `json:"help,omitempty"`
	Type    string   `json:"type"` // size | int | enum | timezone
	Default string   `json:"default"`
	Options []string `json:"options,omitempty"`
	Min     int      `json:"min,omitempty"`
	Max     int      `json:"max,omitempty"`
}

var (
	sizeRe = regexp.MustCompile(`^[1-9][0-9]{0,6}[KMG]?$`)
	pgSize = regexp.MustCompile(`^[1-9][0-9]{0,6}(kB|MB|GB)$`)
	tzRe   = regexp.MustCompile(`^(UTC|[A-Z][A-Za-z_-]{1,30}(/[A-Z][A-Za-z0-9_+-]{1,30}){1,2})$`)
	keyRe  = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
)

func (f Field) valid(v string) bool {
	switch f.Type {
	case "size":
		return sizeRe.MatchString(v)
	case "pgsize":
		return pgSize.MatchString(v)
	case "int":
		n, err := strconv.Atoi(v)
		return err == nil && strconv.Itoa(n) == v && n >= f.Min && n <= f.Max
	case "enum":
		return slices.Contains(f.Options, v)
	case "timezone":
		return tzRe.MatchString(v)
	}
	return false
}

// Normalize fills defaults and validates every value; unknown keys are rejected.
func (c *Config) Normalize(values map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k := range values {
		if !slices.ContainsFunc(c.Fields, func(f Field) bool { return f.Key == k }) {
			return nil, fmt.Errorf("unknown setting %q", k)
		}
	}
	for _, f := range c.Fields {
		v, ok := values[f.Key]
		if !ok || v == "" {
			v = f.Default
		}
		v = strings.TrimSpace(v)
		if !f.valid(v) {
			return nil, fmt.Errorf("invalid value for %s", f.Label)
		}
		out[f.Key] = v
	}
	return out, nil
}

// Render produces the override file content for normalized values.
func (c *Config) Render(values map[string]string) (string, error) {
	keys := make([]string, 0, len(values))
	for k := range values {
		if !keyRe.MatchString(k) {
			return "", errors.New("invalid key")
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# Managed by KitePanel (App Store → Configure). Manual changes are overwritten.\n")
	if c.Format == "cnf" {
		b.WriteString("[mysqld]\n")
	}
	for _, k := range keys {
		v := values[k]
		switch c.Format {
		case "ini", "cnf":
			fmt.Fprintf(&b, "%s = %s\n", k, v)
		case "nginx":
			fmt.Fprintf(&b, "%s %s;\n", k, v)
		case "pg":
			fmt.Fprintf(&b, "%s = '%s'\n", k, v)
		case "redis":
			fmt.Fprintf(&b, "%s %s\n", k, v)
		default:
			return "", errors.New("unknown config format")
		}
	}
	return b.String(), nil
}
