// Command kite-agent runs on each managed server and executes catalog recipes for the controller.
package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/kitepanel/kitepanel"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/kitepanel/kitepanel/internal/agent"
)

// Version is set at build time with -ldflags "-X main.Version=x.y.z";
// without it the VERSION file is used, marked as a dev build.
// -X only works on a variable without a non-constant initializer, so the default is set in init.
var Version string

func init() {
	if Version == "" {
		Version = kitepanel.Version() + "-dev"
	}
}

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "KitePanel agent %s\n\nUsage:\n  kite-agent enroll --url URL --token TOKEN [--fingerprint sha256:..]\n  kite-agent run [--dry-run]\n  kite-agent version\n", Version)
		os.Exit(2)
	}
	defConfig := envOr("KITE_AGENT_CONFIG", "/etc/kite-agent/agent.json")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "enroll":
		fs := flag.NewFlagSet("enroll", flag.ExitOnError)
		url := fs.String("url", "", "controller URL, e.g. https://panel.example.com:7800")
		token := fs.String("token", "", "one-time enrollment token")
		fp := fs.String("fingerprint", "", "controller certificate fingerprint (sha256:...) for self-signed certs")
		cfgPath := fs.String("config", defConfig, "config file")
		fs.Parse(os.Args[2:])
		if *url == "" || *token == "" {
			fatal("--url and --token are required")
		}
		if err := agent.Enroll(ctx, *url, *token, *fp, *cfgPath); err != nil {
			fatal(err.Error())
		}
		fmt.Println("enrolled; credentials saved to", *cfgPath)
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		cfgPath := fs.String("config", defConfig, "config file")
		dry := fs.Bool("dry-run", envBool("KITE_AGENT_DRY_RUN"), "log recipe commands instead of executing them")
		fs.Parse(os.Args[2:])
		cfg, err := agent.LoadConfig(*cfgPath)
		if err != nil {
			fatal(agent.ErrNotEnrolled.Error())
		}
		if os.Geteuid() != 0 && !*dry {
			slog.Warn("not running as root: installs will fail (use --dry-run for testing)")
		}
		agent.New(cfg, Version, *dry).Run(ctx)
	case "version":
		fmt.Println(Version)
	default:
		fatal("unknown command " + os.Args[1])
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func envBool(k string) bool {
	b, _ := strconv.ParseBool(os.Getenv(k))
	return b
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "error:", msg)
	os.Exit(1)
}
