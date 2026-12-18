package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Recovery commands: they work on the data directory directly, so they also help when the
// web panel is down or locks you out. The running panel reads settings at start, so changes
// need a restart (the "kitepanel" server command does it for you).

const restartNote = "Restart the panel to apply it: systemctl restart kitepanel"

// openData loads the config from args and opens the panel database.
func openData(args []string) (*config.Config, *store.Store, error) {
	cfg, err := config.Load(args)
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, nil, err
	}
	return cfg, st, nil
}

// userArg splits "<user> [flags]" and rejects a missing user.
func userArg(args []string, usage string) (string, []string, error) {
	if len(args) < 1 || args[0] == "" || args[0][0] == '-' {
		return "", nil, errors.New("usage: " + usage)
	}
	return args[0], args[1:], nil
}

// panelInfo prints how to reach the panel and its access settings (no secrets).
func panelInfo(args []string) error {
	cfg, st, err := openData(args)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	kv, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return fmt.Errorf("bad listen address %q: %w", cfg.Addr, err)
	}
	scheme := "https"
	if !cfg.TLS {
		scheme = "http"
	}
	entry := kv["entry_path"]
	path := "/"
	if entry != "" {
		path = "/" + entry
	}
	onOff := func(v, off string) string {
		if v == "" || v == off {
			return "off"
		}
		return v
	}

	fmt.Printf("KitePanel %s\n\n", Version)
	fmt.Printf("  Listen address:  %s (%s)\n", cfg.Addr, strings.ToUpper(scheme))
	fmt.Printf("  Entrance path:   %s\n", path)
	for _, ip := range hostIPs() {
		fmt.Printf("  Panel URL:       %s://%s%s\n", scheme, net.JoinHostPort(ip, port), path)
	}
	fmt.Printf("  IP allow-list:   %s\n", onOff(kv["ip_whitelist"], ""))
	fmt.Printf("  Require 2FA:     %s\n", onOff(kv["require_2fa"], "off"))
	recaptcha := "off"
	if kv["recaptcha"] != "" {
		recaptcha = "set up (turn off with: kitepanel recaptcha-off)"
	}
	fmt.Printf("  reCAPTCHA:       %s\n", recaptcha)
	fmt.Printf("  Data directory:  %s\n\n", cfg.DataDir)
	return printUsers(ctx, st)
}

// hostIPs lists the server's own addresses; behind NAT the public IP may differ.
func hostIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || !n.IP.IsGlobalUnicast() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		if ip4 := n.IP.To4(); ip4 != nil && ip4[0] == 172 && ip4[1] == 17 {
			continue // docker0
		}
		out = append(out, n.IP.String())
	}
	if len(out) == 0 {
		out = []string{"SERVER_IP"}
	}
	return out
}

func listUsers(args []string) error {
	_, st, err := openData(args)
	if err != nil {
		return err
	}
	defer st.Close()
	return printUsers(context.Background(), st)
}

func printUsers(ctx context.Context, st *store.Store) error {
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "  USERNAME\tROLE\t2FA\tSTATUS\tLAST SIGN-IN")
	for _, u := range users {
		tfa, status, last := "off", "active", "never"
		if u.TOTPEnabled {
			tfa = "on"
		}
		if u.Disabled {
			status = "disabled"
		}
		if u.LastLoginAt != nil {
			last = time.Unix(*u.LastLoginAt, 0).Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", u.Username, u.Role, tfa, status, last)
	}
	return tw.Flush()
}

// entrance shows, renews or removes the secret entrance path.
func entrance(args []string) error {
	action := "show"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		action, args = args[0], args[1:]
	}
	if action != "show" && action != "new" && action != "off" {
		return errors.New("usage: kitepanel entrance [show|new|off] [-data DIR]")
	}
	_, st, err := openData(args)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	kv, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	switch action {
	case "show":
		if kv["entry_path"] == "" {
			fmt.Println("No entrance path: the panel opens at /")
		} else {
			fmt.Println("Entrance path: /" + kv["entry_path"])
		}
		return nil
	case "new":
		entry := randomString(10, "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789")
		if err := st.SetSettings(ctx, map[string]string{"entry_path": entry}); err != nil {
			return err
		}
		st.Audit(ctx, nil, "cli", "settings.entry_path", "new", "")
		fmt.Println("New entrance path: /" + entry)
	case "off":
		if err := st.SetSettings(ctx, map[string]string{"entry_path": ""}); err != nil {
			return err
		}
		st.Audit(ctx, nil, "cli", "settings.entry_path", "off", "")
		fmt.Println("Entrance path removed: the panel opens at /. Set a new one in Settings afterwards.")
	}
	fmt.Println(restartNote)
	return nil
}

// ipAllowOff clears the IP allow-list that may lock everyone out after an IP change.
func ipAllowOff(args []string) error {
	_, st, err := openData(args)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.SetSettings(ctx, map[string]string{"ip_whitelist": ""}); err != nil {
		return err
	}
	st.Audit(ctx, nil, "cli", "settings.ip_whitelist", "off", "")
	fmt.Println("IP allow-list cleared: the panel accepts sign-ins from any IP address.")
	fmt.Println(restartNote)
	return nil
}

// twoFAOff turns off two-factor sign-in for one user (lost phone and recovery codes).
func twoFAOff(args []string) error {
	name, rest, err := userArg(args, "kitepanel 2fa-off <username> [-data DIR]")
	if err != nil {
		return err
	}
	_, st, err := openData(rest)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	u, err := st.UserByName(ctx, name)
	if err != nil {
		return fmt.Errorf("user %q not found", name)
	}
	if err := st.SetTOTP(ctx, u.ID, "", false); err != nil {
		return err
	}
	st.Audit(ctx, nil, "cli", "user.2fa_disabled", u.Username, "")
	fmt.Printf("Two-factor authentication is off for %s; turn it on again under Profile.\n", u.Username)
	if kv, _ := st.Settings(ctx); kv["require_2fa"] != "" && kv["require_2fa"] != "off" {
		fmt.Println("2FA is required in Settings, so the panel asks to set it up at the next sign-in.")
	}
	return nil
}

// enableUser re-activates a disabled account.
func enableUser(args []string) error {
	name, rest, err := userArg(args, "kitepanel enable-user <username> [-data DIR]")
	if err != nil {
		return err
	}
	_, st, err := openData(rest)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	u, err := st.UserByName(ctx, name)
	if err != nil {
		return fmt.Errorf("user %q not found", name)
	}
	if !u.Disabled {
		fmt.Printf("%s is already active.\n", u.Username)
		return nil
	}
	u.Disabled = false
	if err := st.UpdateUser(ctx, u); err != nil {
		return err
	}
	st.Audit(ctx, nil, "cli", "user.enabled", u.Username, "")
	fmt.Printf("%s is active again.\n", u.Username)
	return nil
}
