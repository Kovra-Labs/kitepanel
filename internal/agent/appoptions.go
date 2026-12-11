package agent

import (
	"context"
	"errors"
	"slices"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// optionPackages expands the packages of the chosen catalog options for one version.
func optionPackages(app *catalog.App, env catalog.Env, ids []string) []string {
	var out []string
	for _, o := range app.Options {
		if slices.Contains(ids, o.ID) {
			for _, p := range o.Packages {
				out = append(out, env.Expand(p))
			}
		}
	}
	return out
}

// AppOptions installs or removes optional packages, then restarts the app's service.
func (e *Executor) AppOptions(ctx context.Context, o spec.AppOptions) error {
	if err := o.Validate(); err != nil {
		return err
	}
	app := catalog.Default.App(o.App)
	if app == nil || len(app.Options) == 0 {
		return errors.New("this app has no options")
	}
	if err := app.Validate(o.Version, append(slices.Clone(o.Install), o.Remove...)); err != nil {
		return err
	}
	env := catalog.Env{Distro: e.OS.ID, Codename: e.OS.Codename, Arch: DpkgArch(), Version: o.Version}
	if d := app.Detect.Dpkg; d != "" && !e.DryRun {
		if _, ok := dpkgInstalledSet(ctx)[env.Expand(d)]; !ok {
			return errors.New(app.Name + " " + o.Version + " is not installed")
		}
	}
	if pkgs := optionPackages(app, env, o.Install); len(pkgs) > 0 {
		if err := e.cmd(ctx, "apt-get", "update"); err != nil {
			return err
		}
		if err := e.checkInstallable(ctx, app, env, pkgs); err != nil {
			return err
		}
		if err := e.cmd(ctx, "apt-get", append([]string{"install", "-y", "--no-install-recommends"}, pkgs...)...); err != nil {
			return err
		}
	}
	if pkgs := optionPackages(app, env, o.Remove); len(pkgs) > 0 {
		if err := e.cmd(ctx, "apt-get", append([]string{"remove", "-y"}, pkgs...)...); err != nil {
			return err
		}
	}
	if name, err := serviceName(o.App, o.Version); err == nil {
		return e.cmd(ctx, "systemctl", "restart", name)
	}
	return nil
}

// appOptions lists an installed app's options and which are installed now.
func (r *RPC) appOptions(ctx context.Context, req protocol.Request) (any, error) {
	var q struct {
		App     string `json:"app"`
		Version string `json:"version"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	app := catalog.Default.App(q.App)
	if app == nil || app.Validate(q.Version, nil) != nil {
		return nil, userErr("app not found")
	}
	env := catalog.Env{Version: q.Version}
	have := dpkgInstalledSet(ctx)
	type opt struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
		Default   bool   `json:"default"`
	}
	out := []opt{}
	for _, o := range app.Options {
		in := len(o.Packages) > 0
		for _, p := range o.Packages {
			if _, ok := have[env.Expand(p)]; !ok {
				in = false
			}
		}
		out = append(out, opt{ID: o.ID, Name: o.Name, Installed: in, Default: o.Default})
	}
	return out, nil
}
