// Package catalog is the App Store: environments, their official sources and install recipes.
// The same embedded catalog is compiled into controller and agent, so the agent only
// ever runs recipes it ships with; the controller sends an app id, version and options.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed catalog.json
var raw []byte

type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Upstream struct {
	Type    string `json:"type"`
	Product string `json:"product"`
}

type Option struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Packages []string `json:"packages,omitempty"`
	Default  bool     `json:"default,omitempty"`
}

type Detect struct {
	Dpkg string `json:"dpkg,omitempty"`
	Path string `json:"path,omitempty"`
	Glob string `json:"glob,omitempty"`
}

type Step struct {
	Op        string            `json:"op"`
	When      map[string]string `json:"when,omitempty"`
	URL       string            `json:"url,omitempty"`
	SHA256URL string            `json:"sha256_url,omitempty"`
	Keyring   string            `json:"keyring,omitempty"`
	File      string            `json:"file,omitempty"`
	Line      string            `json:"line,omitempty"`
	Packages  []string          `json:"packages,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Name      string            `json:"name,omitempty"`
	Action    string            `json:"action,omitempty"`
	Path      string            `json:"path,omitempty"`
	Dest      string            `json:"dest,omitempty"`
	Mode      string            `json:"mode,omitempty"`
	Extract   bool              `json:"extract,omitempty"`
	Strip     int               `json:"strip,omitempty"`
}

type App struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Category    string    `json:"category"`
	Description string    `json:"description"`
	Homepage    string    `json:"homepage"`
	Source      string    `json:"source"`
	Upstream    *Upstream `json:"upstream,omitempty"`
	Versions    []string  `json:"versions"`
	Multi       bool      `json:"multi,omitempty"`
	Conflicts   []string  `json:"conflicts,omitempty"`
	Requires    []string  `json:"requires,omitempty"`
	Service     string    `json:"service,omitempty"`
	PerSite     bool      `json:"per_site,omitempty"` // each website runs its own process; the package's service stays off
	Port        int       `json:"port,omitempty"`     // default TCP port; another free one is picked at install if taken
	Options     []Option  `json:"options,omitempty"`
	Config      *Config   `json:"config,omitempty"`
	Files       []File    `json:"files,omitempty"`
	Data        []string  `json:"data,omitempty"` // settings, data and logs deleted when the app is removed with purge
	Detect      Detect    `json:"-"`
	Install     []Step    `json:"-"`
	Update      []Step    `json:"-"`
	Remove      []Step    `json:"-"`
}

// File is a raw configuration file admins may edit; {version} is expanded.
type File struct {
	Path   string   `json:"path"`
	Label  string   `json:"label"`
	Test   []string `json:"test,omitempty"`   // validation command, run before applying
	Apply  string   `json:"apply,omitempty"`  // reload | restart | "" (nothing)
	Format string   `json:"format,omitempty"` // json: must parse
	Create bool     `json:"create,omitempty"` // may not exist yet
}

// FileFor returns the catalog file whose expanded path is p.
func (a *App) FileFor(version, p string) (File, bool) {
	env := Env{Version: version}
	for _, f := range a.Files {
		if env.Expand(f.Path) == p {
			test := make([]string, len(f.Test))
			for i, t := range f.Test {
				test[i] = env.Expand(t)
			}
			f.Path, f.Test = p, test
			return f, true
		}
	}
	return File{}, false
}

// appJSON mirrors App but exposes recipe fields for decoding.
type appJSON struct {
	App
	Config  *configJSON `json:"config"`
	Detect  Detect      `json:"detect"`
	Install []Step      `json:"install"`
	Update  []Step      `json:"update"`
	Remove  []Step      `json:"remove"`
}

type configJSON struct {
	File    string   `json:"file"`
	Also    []string `json:"also"`
	Include string   `json:"include"`
	Format  string   `json:"format"`
	Test    []string `json:"test"`
	Apply   string   `json:"apply"`
	Fields  []Field  `json:"fields"`
}

type Catalog struct {
	Categories []Category
	Apps       []*App
	byID       map[string]*App
}

var Default = mustLoad()

func mustLoad() *Catalog {
	var doc struct {
		Categories []Category `json:"categories"`
		Apps       []appJSON  `json:"apps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		panic("catalog: " + err.Error())
	}
	c := &Catalog{Categories: doc.Categories, byID: map[string]*App{}}
	for i := range doc.Apps {
		a := doc.Apps[i].App
		a.Detect, a.Install, a.Update, a.Remove = doc.Apps[i].Detect, doc.Apps[i].Install, doc.Apps[i].Update, doc.Apps[i].Remove
		if cj := doc.Apps[i].Config; cj != nil {
			a.Config = &Config{File: cj.File, Also: cj.Also, Include: cj.Include, Format: cj.Format, Test: cj.Test, Apply: cj.Apply, Fields: cj.Fields}
		}
		if a.Update == nil {
			a.Update = a.Install
		}
		app := a
		c.Apps = append(c.Apps, &app)
		c.byID[a.ID] = &app
	}
	return c
}

func (c *Catalog) App(id string) *App { return c.byID[id] }

// Actions accepted by the agent for apps.
const (
	ActionInstall = "app.install"
	ActionUpdate  = "app.update"
	ActionRemove  = "app.remove"
)

var optionRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Validate checks that version and options are ones the catalog declares.
func (a *App) Validate(version string, options []string) error {
	if !slices.Contains(a.Versions, version) {
		return fmt.Errorf("unsupported version %q for %s", version, a.ID)
	}
	for _, o := range options {
		if !optionRe.MatchString(o) || !slices.ContainsFunc(a.Options, func(x Option) bool { return x.ID == o }) {
			return fmt.Errorf("unknown option %q for %s", o, a.ID)
		}
	}
	return nil
}

// Env describes the target host used to resolve recipe templates.
type Env struct {
	Distro   string // ubuntu | debian
	Codename string // noble, trixie, ...
	Arch     string // dpkg arch: amd64 | arm64
	Version  string
}

// MArch returns the machine arch name used by upstream tarballs (x86_64/aarch64).
func (e Env) MArch() string {
	if e.Arch == "arm64" {
		return "aarch64"
	}
	return "x86_64"
}

// NodeArch returns the Node.js dist arch (x64/arm64).
func (e Env) NodeArch() string {
	if e.Arch == "arm64" {
		return "arm64"
	}
	return "x64"
}

func (e Env) Expand(s string) string {
	return strings.NewReplacer(
		"{version}", e.Version, "{distro}", e.Distro, "{codename}", e.Codename,
		"{arch}", e.Arch, "{march}", e.MArch(),
	).Replace(s)
}

// Plan resolves the steps for an action: filters by `when`, expands templates and options.
func (a *App) Plan(action string, env Env, options []string) ([]Step, error) {
	var src []Step
	switch action {
	case ActionInstall:
		src = a.Install
	case ActionUpdate:
		src = a.Update
	case ActionRemove:
		src = a.Remove
	default:
		return nil, fmt.Errorf("unknown action %q", action)
	}
	vars := map[string]string{"distro": env.Distro, "version": env.Version, "codename": env.Codename}
	var out []Step
	for _, s := range src {
		if !matches(s.When, vars) {
			continue
		}
		r := s
		r.When = nil
		r.URL, r.SHA256URL, r.Line, r.Path, r.Dest, r.Name = env.Expand(s.URL), env.Expand(s.SHA256URL), env.Expand(s.Line), env.Expand(s.Path), env.Expand(s.Dest), env.Expand(s.Name)
		r.Args = nil
		for _, x := range s.Args {
			r.Args = append(r.Args, env.Expand(x))
		}
		r.Packages = nil
		for _, p := range s.Packages {
			if p == "@options" {
				for _, o := range a.Options {
					if slices.Contains(options, o.ID) {
						for _, op := range o.Packages {
							r.Packages = append(r.Packages, env.Expand(op))
						}
					}
				}
				continue
			}
			r.Packages = append(r.Packages, env.Expand(p))
		}
		out = append(out, r)
	}
	return out, nil
}

func matches(when, vars map[string]string) bool {
	for k, v := range when {
		if vars[k] != v {
			return false
		}
	}
	return true
}
