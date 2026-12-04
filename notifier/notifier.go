// Package notifier is the Telegram side of Pulse: it sends state-change
// notifications, answers the /status command, and restricts both to the
// whitelisted user IDs.
package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"pulse/portcheck"
	"pulse/probe"
	"pulse/status"
)

// Notifier owns the Telegram bot.
type Notifier struct {
	bot     *tele.Bot
	userIDs []int64
	allowed map[int64]bool
	targets []probe.Target
	reg     *status.Registry
	events  <-chan probe.Event
	loc     *time.Location
}

// New creates the Telegram bot and verifies the token. Timestamps in
// the messages are rendered in loc; a nil loc means time.Local.
func New(token string, userIDs []int64, targets []probe.Target, reg *status.Registry, events <-chan probe.Event, loc *time.Location) (*Notifier, error) {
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
	if loc == nil {
		loc = time.Local
	}
	return &Notifier{
		bot:     b,
		userIDs: userIDs,
		allowed: allowed,
		targets: targets,
		reg:     reg,
		events:  events,
		loc:     loc,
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

	n.broadcast(ctx, startupMessage(n.targets, portcheck.Port))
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

// consumeEvents forwards probe state changes to the whitelisted users.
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

// sendFarewell broadcasts the goodbye message with its own short-lived
// context, because the shutdown context is already cancelled.
func (n *Notifier) sendFarewell() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	n.broadcast(ctx, "🏁 Pulse stopped.")
}

// handleStatus replies with the current status of every target.
func (n *Notifier) handleStatus(c tele.Context) error {
	return c.Reply(n.statusMessage())
}

// at renders t in the configured time zone as date and time; the zone
// governs the wall clock but is not shown.
func (n *Notifier) at(t time.Time) string {
	return t.In(n.loc).Format("2006-01-02 15:04:05")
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

func startupMessage(targets []probe.Target, port int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🟢 Pulse started, monitoring %d server(s) with ICMP ping and TCP %d checks:", len(targets), port)
	for _, t := range targets {
		fmt.Fprintf(&b, "\n• %s (%s)", t.Alias, t.Host)
	}
	return b.String()
}

func eventMessage(ev probe.Event) string {
	what := fmt.Sprintf("%s (%s)", ev.Alias, ev.Host)
	if ev.Port != 0 {
		what = fmt.Sprintf("%s (%s) port %d", ev.Alias, ev.Host, ev.Port)
	}
	switch ev.To {
	case status.StateDown:
		return fmt.Sprintf("🔴 %s is DOWN\nLast error: %s", what, ev.Err)
	case status.StateUp:
		return fmt.Sprintf("🟢 %s is back UP (down for %s)", what, ev.Downtime.Round(time.Second))
	default:
		return fmt.Sprintf("%s: state changed from %s to %s", what, ev.From, ev.To)
	}
}

// statusMessage renders the per-server list shown by /status: one
// merged row per server carrying both independent results (ICMP ping
// and TCP port), with timestamps in the configured time zone.
func (n *Notifier) statusMessage() string {
	var b strings.Builder
	b.WriteString("Pulse status:")
	ping, port := n.reg.PingSnapshot(), n.reg.PortSnapshot()
	unknown := status.Status{State: status.StateUnknown}
	for _, t := range n.targets {
		pst, ok := ping[t.Alias]
		if !ok {
			pst = unknown
		}
		qst, ok := port[t.Alias]
		if !ok {
			qst = unknown
		}
		b.WriteString("\n")
		b.WriteString(serverLine(t, pst, qst, n.at))
	}
	return b.String()
}

// serverLine renders one merged row of the /status list: the overall
// state icon followed by both checks' inline results. The icon is red
// when any check is down, green when everything known is up, and white
// only while no check has completed yet.
func serverLine(t probe.Target, ping, port status.Status, at func(time.Time) string) string {
	if ping.State == status.StateUnknown && port.State == status.StateUnknown {
		return fmt.Sprintf("⚪ %s (%s): not checked yet", t.Alias, t.Host)
	}

	icon := "🟢"
	if ping.State == status.StateDown || port.State == status.StateDown {
		icon = "🔴"
	}

	fragments := []string{
		checkFragment("ping", ping, at),
		checkFragment(strconv.Itoa(portcheck.Port), port, at),
	}
	if ping.State == status.StateUp && port.State == status.StateUp {
		last := ping.LastCheck
		if port.LastCheck.Before(last) {
			last = port.LastCheck
		}
		fragments = append(fragments, "last check "+at(last))
	}
	return fmt.Sprintf("%s %s (%s): %s", icon, t.Alias, t.Host, strings.Join(fragments, ", "))
}

// checkFragment renders one check's inline result for a merged row.
func checkFragment(label string, st status.Status, at func(time.Time) string) string {
	switch st.State {
	case status.StateUp:
		return label + " up"
	case status.StateDown:
		return fmt.Sprintf("%s down since %s — %s", label, at(st.DownSince), st.LastErr)
	default:
		return label + " not checked yet"
	}
}
