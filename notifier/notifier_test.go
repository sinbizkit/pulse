package notifier

import (
	"testing"
	"time"

	"pulse/portcheck"
	"pulse/probe"
	"pulse/status"
)

// msk is a fixed +03:00 zone: it makes the expected strings exact and
// proves the configured zone still governs the wall clock even though
// it is no longer displayed.
var msk = time.FixedZone("MSK", 3*60*60)

func atFunc() func(time.Time) string {
	return func(t time.Time) string { return t.In(msk).Format("2006-01-02 15:04:05") }
}

func TestServerLine(t *testing.T) {
	// 09:00:05 UTC renders as 12:00:05 in the +03:00 zone.
	base := time.Date(2026, 12, 4, 9, 0, 5, 0, time.UTC)
	tg := probe.Target{Alias: "web", Host: "example.com"}
	up := status.Status{State: status.StateUp, LastCheck: base}
	down := status.Status{State: status.StateDown, DownSince: base, LastErr: "connect: connection refused"}
	unknown := status.Status{State: status.StateUnknown}

	cases := []struct {
		name       string
		ping, port status.Status
		want       string
	}{
		{
			"both unknown",
			unknown, unknown,
			"⚪ web (example.com): not checked yet",
		},
		{
			"both up",
			up, up,
			"🟢 web (example.com): ping up, 443 up, last check 2026-12-04 12:00:05",
		},
		{
			"ping up, port down",
			up, down,
			"🔴 web (example.com): ping up, 443 down since 2026-12-04 12:00:05 — connect: connection refused",
		},
		{
			"ping down, port up",
			down, up,
			"🔴 web (example.com): ping down since 2026-12-04 12:00:05 — connect: connection refused, 443 up",
		},
		{
			"both down",
			down, down,
			"🔴 web (example.com): ping down since 2026-12-04 12:00:05 — connect: connection refused, 443 down since 2026-12-04 12:00:05 — connect: connection refused",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := serverLine(tg, tc.ping, tc.port, atFunc()); got != tc.want {
				t.Errorf("serverLine:\n got  %q\n want %q", got, tc.want)
			}
		})
	}
}

func TestServerLineLastCheckUsesOldest(t *testing.T) {
	tg := probe.Target{Alias: "web", Host: "example.com"}
	ping := status.Status{State: status.StateUp, LastCheck: time.Date(2026, 12, 4, 9, 0, 5, 0, time.UTC)}
	port := status.Status{State: status.StateUp, LastCheck: time.Date(2026, 12, 4, 9, 0, 7, 0, time.UTC)}

	want := "🟢 web (example.com): ping up, 443 up, last check 2026-12-04 12:00:05"
	if got := serverLine(tg, ping, port, atFunc()); got != want {
		t.Errorf("serverLine:\n got  %q\n want %q", got, want)
	}
}

func TestStatusMessage(t *testing.T) {
	n := &Notifier{
		targets: []probe.Target{{Alias: "web", Host: "example.com"}, {Alias: "router", Host: "192.168.1.1"}},
		reg:     status.NewRegistry([]string{"web", "router"}),
		loc:     msk,
	}
	base := time.Date(2026, 12, 4, 9, 0, 5, 0, time.UTC)
	n.reg.UpdatePing("web", status.Status{State: status.StateUp, LastCheck: base})
	n.reg.UpdatePort("web", status.Status{State: status.StateUp, LastCheck: base})
	n.reg.UpdatePing("router", status.Status{State: status.StateDown, DownSince: base, LastErr: "await reply: i/o timeout"})
	n.reg.UpdatePort("router", status.Status{State: status.StateUp, LastCheck: base})

	want := "Pulse status:\n" +
		"🟢 web (example.com): ping up, 443 up, last check 2026-12-04 12:00:05\n" +
		"🔴 router (192.168.1.1): ping down since 2026-12-04 12:00:05 — await reply: i/o timeout, 443 up"
	if got := n.statusMessage(); got != want {
		t.Errorf("statusMessage:\n got  %q\n want %q", got, want)
	}
}

func TestEventMessage(t *testing.T) {
	pingDown := probe.Event{Alias: "web", Host: "example.com", To: status.StateDown, Err: "await reply: i/o timeout"}
	if got, want := eventMessage(pingDown), "🔴 web (example.com) is DOWN\nLast error: await reply: i/o timeout"; got != want {
		t.Errorf("ping down message:\n got  %q\n want %q", got, want)
	}

	portUp := probe.Event{Alias: "web", Host: "example.com", Port: portcheck.Port, To: status.StateUp, Downtime: 90 * time.Second}
	if got, want := eventMessage(portUp), "🟢 web (example.com) port 443 is back UP (down for 1m30s)"; got != want {
		t.Errorf("port up message:\n got  %q\n want %q", got, want)
	}
}
