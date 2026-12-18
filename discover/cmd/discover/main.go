// Command discover recommends series from Jellyfin watch history, downloads
// the start of each through Scryer into a size-capped pool, and promotes or
// evicts them based on what gets watched.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/maartenpeels/mmm/discover/internal/config"
	"github.com/maartenpeels/mmm/discover/internal/engine"
	"github.com/maartenpeels/mmm/discover/internal/jellyfin"
	"github.com/maartenpeels/mmm/discover/internal/schedule"
	"github.com/maartenpeels/mmm/discover/internal/scryer"
	"github.com/maartenpeels/mmm/discover/internal/tmdb"
)

const usage = `usage: discover [run | once | check [--write]]

  run    run every day at DISCOVER_RUN_AT (default)
  once   run one pass now and exit
  check  verify the config, API keys and Scryer access; --write also
         creates the Scryer tag, which proves the key may make changes`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type clients struct {
	scryer   *scryer.Client
	jellyfin *jellyfin.Client
	tmdb     *tmdb.Client
}

// A stack redeploy starts Scryer and Jellyfin together with discover, and
// Jellyfin can take about five minutes before it answers.
const (
	startupWait  = 10 * time.Minute
	startupRetry = 15 * time.Second
)

// checkUntilReady repeats the check until it passes or wait runs out, and
// prints only the last attempt.
func checkUntilReady(ctx context.Context, w io.Writer, log *slog.Logger, cfg config.Config, c clients, wait, every time.Duration) error {
	deadline := time.Now().Add(wait)
	for logged := false; ; logged = true {
		var out bytes.Buffer
		err := check(ctx, &out, cfg, c, false)
		if err == nil || !time.Now().Add(every).Before(deadline) {
			io.Copy(w, &out)
			return err
		}
		if !logged {
			log.Info("startup check failed; retrying while services start", "for_up_to", wait)
		}
		select {
		case <-ctx.Done():
			io.Copy(w, &out)
			return ctx.Err()
		case <-time.After(every):
		}
	}
}

func run(args []string, stdout io.Writer) error {
	cmd := "run"
	if len(args) > 0 {
		cmd = args[0]
	}
	if cmd != "run" && cmd != "once" && cmd != "check" {
		return fmt.Errorf("unknown command %q\n%s", cmd, usage)
	}

	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if cfg.Debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c := clients{
		scryer:   &scryer.Client{URL: cfg.ScryerURL, APIKey: cfg.ScryerAPIKey},
		jellyfin: &jellyfin.Client{URL: cfg.JellyfinURL, APIKey: cfg.JellyfinAPIKey},
		tmdb:     &tmdb.Client{APIKey: cfg.TMDBAPIKey},
	}
	if cmd == "check" {
		return check(ctx, stdout, cfg, c, len(args) > 1 && args[1] == "--write")
	}

	e := engine.New(cfg, c.scryer, c.jellyfin, c.tmdb, log)
	if cmd == "once" {
		return e.Run(ctx)
	}

	log.Info("started", "dry_run", cfg.DryRun, "run_at", cfg.RunAt, "scope", cfg.Rules.Scope.String(),
		"budget_gb", cfg.BudgetBytes/config.GiB)
	// Under Portainer the log is the only place to see a check, so run one
	// at startup; keep going on failure rather than crash-looping.
	if err := checkUntilReady(ctx, stdout, log, cfg, c, startupWait, startupRetry); err != nil {
		log.Error("startup check failed; fix the settings above and redeploy")
	}
	pass := func(ctx context.Context) {
		if err := e.Run(ctx); err != nil && ctx.Err() == nil {
			log.Error("run failed", "err", err)
		}
	}
	if cfg.RunOnStart {
		pass(ctx)
	}
	return schedule.Daily(ctx, cfg.RunAt, pass, func(next time.Time) {
		log.Info("next run", "at", next.Format(time.RFC3339))
	})
}
