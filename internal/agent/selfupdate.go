package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/updater"
)

// selfUpdate replaces this agent with the same signed release the panel uses. The signature is
// checked with the key compiled into the agent, and only newer versions are accepted.
func (a *Agent) selfUpdate(ctx context.Context, job protocol.Job, log func(string)) error {
	var u spec.AgentUpdate
	if json.Unmarshal(job.Payload, &u) != nil {
		return errors.New("invalid payload")
	}
	if err := u.Validate(); err != nil {
		return err
	}
	if a.dryRun {
		log("[dry-run] would update kite-agent " + a.version + " -> " + u.Version)
		return nil
	}
	up := updater.ForMember(u.Repo, a.version, updater.AgentMember())
	if !up.Signed() {
		return updater.ErrUnsigned
	}
	log("==> downloading and verifying kite-agent " + u.Version)
	if err := up.ApplyVersion(ctx, u.Version); err != nil {
		return err
	}
	log("==> kite-agent " + a.version + " -> " + u.Version + " installed, restarting")
	return nil
}

// restartAgent exits once the job result has been sent; systemd starts the new binary.
func restartAgent() {
	time.Sleep(2 * time.Second)
	slog.Info("restarting after self-update")
	os.Exit(0)
}
