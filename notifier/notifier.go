// Package notifier is the Telegram side of Pulse: it sends state-change
// notifications, answers the /status command, and restricts both to the
// whitelisted user IDs.
package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"pulse/pinger"
	"pulse/status"
)

// Notifier owns the Telegram bot.
type Notifier struct {
	bot     *tele.Bot
	userIDs []int64
	allowed map[int64]bool
	targets []pinger.Target
	reg     *status.Registry
	events  <-chan pinger.Event
}

// New creates the Telegram bot and verifies the token.
func New(token string, userIDs []int64, targets []pinger.Target, reg *status.Registry, events <-chan pinger.Event) (*Notifier, error) {
	b, err := tele.NewBot(tele.Settings{
		Token:   token,
		Poller:  &tele.LongPoller{Timeout: 10 * time.Second},
		Updates: 64,
	})
	if err != nil {
		return nil, fmt.Errorf("create telegram bot: %w", err)
	}
	allowed := make(map[int64]bool, len(userIDs))
	for _, id := range userIDs {
		allowed[id] = true
	}
	return &Notifier{
		bot:     b,
		userIDs: userIDs,
		allowed: allowed,
		targets: targets,
		reg:     reg,
		events:  events,
	}, nil
}

// Run sends the startup message, starts the long-poll update receiver
// and the state-change consumer, and blocks until ctx is cancelled or
// the receiver fails. On graceful shutdown it stops polling and sends a
// best-effort goodbye message.
func (n *Notifier) Run(ctx context.Context) error {
	// Whitelist middleware: updates from anyone else are dropped
	// silently before any handler runs.
	n.bot.Use(func(next tele.HandlerFunc) tele.HandlerFunc {
		return func(c tele.Context) error {
			sender := c.Sender()
			if sender == nil || !n.allowed[sender.ID] {
				if sender != nil {
					slog.Warn("ignoring update from non-whitelisted sender", "sender_id", sender.ID)
				}
				return nil
			}
			return next(c)
		}
	})

	// /status (and /start, which every new user types first) both reply
	// with the current server list.
	n.bot.Handle("/start", n.handleStatus)
	n.bot.Handle("/status", n.handleStatus)

	if err := n.bot.SetCommands([]tele.Command{
		{Text: "status", Description: "Show the current server statuses"},
	}); err != nil {
		slog.Warn("failed to set bot command list", "err", err)
	}

	n.broadcast(ctx, startupMessage(n.targets))
	go n.consumeEvents(ctx)

	// Long-poll receiver; telebot v3 Start() blocks until Stop() and
	// retries transient polling errors internally.
	go n.bot.Start()

	<-ctx.Done()

	// Graceful shutdown.
	n.bot.Stop()
	n.sendFarewell()
	return nil
}

// sendFarewell broadcasts the goodbye message with its own short-lived
// context, because the shutdown context is already cancelled.
func (n *Notifier) sendFarewell() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	n.broadcast(ctx, "🏁 Pulse stopped.")
}

// consumeEvents forwards pinger state changes to the whitelisted users.
func (n *Notifier) consumeEvents(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-n.events:
			n.broadcast(ctx, eventMessage(ev))
		}
	}
}

// handleStatus replies with the current status of every target.
func (n *Notifier) handleStatus(c tele.Context) error {
	return c.Reply(statusMessage(n.targets, n.reg.Snapshot()))
}

// broadcast sends text to every whitelisted user, best-effort.
func (n *Notifier) broadcast(ctx context.Context, text string) {
	for _, id := range n.userIDs {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if _, err := n.bot.Send(tele.ChatID(id), text); err != nil {
			slog.Warn("failed to notify user", "user_id", id, "err", err)
		}
	}
}

func startupMessage(targets []pinger.Target) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🟢 Pulse started, monitoring %d server(s):", len(targets))
	for _, t := range targets {
		fmt.Fprintf(&b, "\n• %s (%s)", t.Alias, t.Host)
	}
	return b.String()
}

func eventMessage(ev pinger.Event) string {
	switch ev.To {
	case status.StateDown:
		return fmt.Sprintf("🔴 %s (%s) is DOWN\nLast error: %s", ev.Alias, ev.Host, ev.Err)
	case status.StateUp:
		return fmt.Sprintf("🟢 %s (%s) is back UP (down for %s)", ev.Alias, ev.Host, ev.Downtime.Round(time.Second))
	default:
		return fmt.Sprintf("%s (%s): state changed from %s to %s", ev.Alias, ev.Host, ev.From, ev.To)
	}
}

func statusMessage(targets []pinger.Target, snap map[string]status.Status) string {
	var b strings.Builder
	b.WriteString("Pulse status:")
	for _, t := range targets {
		st, ok := snap[t.Alias]
		if !ok {
			st = status.Status{State: status.StateUnknown}
		}
		switch st.State {
		case status.StateUp:
			fmt.Fprintf(&b, "\n🟢 %s (%s): up, last check %s", t.Alias, t.Host, st.LastCheck.Format("15:04:05"))
		case status.StateDown:
			fmt.Fprintf(&b, "\n🔴 %s (%s): down since %s — %s", t.Alias, t.Host, st.DownSince.Format("15:04:05"), st.LastErr)
		default:
			fmt.Fprintf(&b, "\n⚪ %s (%s): not checked yet", t.Alias, t.Host)
		}
	}
	return b.String()
}
