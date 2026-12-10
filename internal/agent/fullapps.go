package agent

import (
	"context"
	"io"
	"slices"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// fullApp is App Store software that was installed when a full backup was made.
type fullApp struct {
	ID      string   `json:"id"`
	Version string   `json:"version"`
	Options []string `json:"options,omitempty"` // e.g. PHP extensions
}

// backupApps lists the software installed here, with the options whose packages are
// all installed.
func backupApps(ctx context.Context) []fullApp {
	pkgs := dpkgInstalledSet(ctx)
	var out []fullApp
	for _, a := range DetectApps(ctx) {
		f := fullApp{ID: a.ID, Version: a.Version}
		if app := catalog.Default.App(a.ID); app != nil {
			f.Options = optionsIn(app, a.Version, pkgs)
		}
		out = append(out, f)
	}
	return out
}

// optionsIn returns the app's options whose packages are all in pkgs.
func optionsIn(app *catalog.App, version string, pkgs map[string]string) []string {
	env := catalog.Env{Version: version}
	var out []string
	for _, o := range app.Options {
		all := len(o.Packages) > 0
		for _, p := range o.Packages {
			if _, ok := pkgs[env.Expand(p)]; !ok {
				all = false
			}
		}
		if all {
			out = append(out, o.ID)
		}
	}
	return out
}

// addOptions installs the packages of options an installed app lacks.
func (e *Executor) addOptions(ctx context.Context, a fullApp) error {
	app := catalog.Default.App(a.ID)
	if app == nil || len(a.Options) == 0 {
		return nil
	}
	have := optionsIn(app, a.Version, dpkgInstalledSet(ctx))
	env := catalog.Env{Distro: e.OS.ID, Codename: e.OS.Codename, Arch: DpkgArch(), Version: a.Version}
	var pkgs []string
	for _, o := range app.Options {
		if slices.Contains(a.Options, o.ID) && !slices.Contains(have, o.ID) {
			for _, p := range o.Packages {
				pkgs = append(pkgs, env.Expand(p))
			}
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	e.Log("adding " + app.Name + " " + a.Version + " options used on the backed up server")
	update := true
	return e.step(ctx, app, env, catalog.Step{Op: "apt_install", Packages: pkgs}, &update)
}

// installMissingApps installs the backup's software that this server lacks, so restored
// websites and databases run as before. Requirements go first; software that conflicts
// with what is installed (MySQL vs MariaDB) is left out with a warning.
func (e *Executor) installMissingApps(ctx context.Context, want []fullApp, warn func(string)) {
	have := func() []protocol.InstalledApp { return DetectApps(ctx) }
	installed := have()
	is := func(id, v string) bool {
		return slices.ContainsFunc(installed, func(a protocol.InstalledApp) bool { return a.ID == id && (v == "" || a.Version == v) })
	}
	todo := []fullApp{}
	for _, a := range want {
		app := catalog.Default.App(a.ID)
		if app == nil || app.Validate(a.Version, a.Options) != nil {
			continue
		}
		if !is(a.ID, a.Version) {
			todo = append(todo, a)
		} else if err := e.addOptions(ctx, a); err != nil {
			warn(app.Name + " " + a.Version + " options: " + err.Error())
		}
	}
	for len(todo) > 0 {
		progress := false
		for i := 0; i < len(todo); i++ {
			a := todo[i]
			app := catalog.Default.App(a.ID)
			ready := true
			for _, r := range app.Requires {
				if !is(r, "") && slices.ContainsFunc(todo, func(t fullApp) bool { return t.ID == r }) {
					ready = false // installed later in this loop
				}
			}
			if !ready {
				continue
			}
			todo = slices.Delete(todo, i, i+1)
			i--
			progress = true
			skip := ""
			if !app.Multi && is(a.ID, "") {
				skip = "another version is installed"
			}
			for _, c := range app.Conflicts {
				if is(c, "") {
					skip = "it conflicts with installed " + catalog.Default.App(c).Name
				}
			}
			if skip != "" {
				warn(app.Name + " " + a.Version + " not installed: " + skip)
				continue
			}
			e.Log("installing " + app.Name + " " + a.Version + " (it was installed on the backed up server)")
			if err := e.Run(ctx, protocol.Job{Action: catalog.ActionInstall, App: a.ID, Version: a.Version, Options: a.Options}); err != nil {
				warn(app.Name + " " + a.Version + " could not be installed: " + err.Error())
				continue
			}
			installed = have()
		}
		if !progress {
			for _, a := range todo {
				warn(a.ID + " " + a.Version + " not installed: its requirements are missing")
			}
			return
		}
	}
}

// restoreSiteData puts a website's home folder back: files from the backup are written
// over the folder as the website's user; anything else there stays.
func (e *Executor) restoreSiteData(ctx context.Context, s spec.FullSite, r io.Reader) error {
	if e.DryRun {
		e.Log("would restore " + spec.SiteDataDir(s.Domain, s.Flat))
		return nil
	}
	return e.tarExtract(ctx, s.User, r)(spec.SiteDataDir(s.Domain, s.Flat))
}
