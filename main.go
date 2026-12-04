// Command pulse is a daemon that pings the configured servers on a set
// interval, checks their TCP 443 ports, and reports every state change
// through a Telegram bot.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sync/errgroup"

	"pulse/config"
	"pulse/notifier"
	"pulse/pinger"
	"pulse/portcheck"
	"pulse/probe"
	"pulse/status"
)

func main() {
	if err := run(); err != nil {
		slog.Error("pulse exited", "error", err)
		os.Exit(1)
	}
	slog.Info("pulse stopped gracefully")
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.Info("settings loaded",
		"servers", len(cfg.Servers),
		"whitelisted_users", len(cfg.UserIDs),
		"interval", cfg.Interval.String())

	// SIGINT/SIGTERM translate into context cancellation so every
	// goroutine shuts down gracefully.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	targets := make([]probe.Target, 0, len(cfg.Servers))
	aliases := make([]string, 0, len(cfg.Servers))
	for _, s := range cfg.Servers {
		targets = append(targets, probe.Target{Alias: s.Alias, Host: s.Host})
		aliases = append(aliases, s.Alias)
	}

	reg := status.NewRegistry(aliases)
	events := make(chan probe.Event, 4*len(targets))

	// Fail fast on an invalid bot token before any probing starts.
	n, err := notifier.New(cfg.Token, cfg.UserIDs, targets, reg, events, cfg.Location)
	if err != nil {
		return err
	}

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return pinger.New(targets, cfg.Interval, 0, reg, events).Run(gctx)
	})
	g.Go(func() error {
		return portcheck.New(targets, cfg.Interval, 0, reg, events).Run(gctx)
	})
	g.Go(func() error {
		return n.Run(gctx)
	})

	return g.Wait()
}
