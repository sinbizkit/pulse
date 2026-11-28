# AGENTS.md

Compact guidance for OpenCode agents working in this repo. User-facing docs (env var table, sysctl setup, run instructions) live in `README.md` — keep it in sync when changing settings or behavior.

## Commands

- Build: `go build -o pulse .` (binary at repo root, gitignored)
- Full check: `gofmt -l .` (must print nothing) → `go vet ./...` → `go test ./...`
- One package: `go test ./config/` — one test: `go test -run TestStateMachineTransitions ./pinger`
- All unit tests are hermetic: no network, no ICMP sockets, no fixtures. Safe to run anywhere.

## Environment quirks (this sandbox)

- No system Go. Toolchain is installed at `~/.local/go` (1.27.x, PATH injected via `/etc/sandbox-persistent.sh`). If a shell can't find `go`, use `bash -l -c "go ..."`.
- `api.telegram.org` is firewalled (403): the bot can't be live-tested here. `notifier.New` (which validates the token via getMe) fails with a confusing JSON parse error from the proxy body — that's the proxy, not a code bug.
- Unprivileged ICMP is disabled (`net.ipv4.ping_group_range` = `1 0`, no root): `icmp.ListenPacket("udp4", ...)` returns permission denied. The error path is verified; success paths are covered only by the state-machine unit tests. Don't "fix" these failures.

## Architecture / wiring

- `main.go` wires everything: `config.Load` → `signal.NotifyContext` (SIGINT/SIGTERM) → top-level `errgroup` running `pinger` and `notifier`.
- `pinger` and `notifier` communicate only via the `status.Registry` (pinger writes every probe result) and the `chan pinger.Event` (state transitions). `notifier` imports `pinger` for `Event`/`Target`; the reverse import would be a cycle.
- Each per-server probe goroutine opens its own `icmp.PacketConn` (`"udp4"`). The kernel demultiplexes unprivileged ICMP sockets, so replies are matched by sequence only, not ID. Note: the x/net API is `icmp.ListenPacket` — there is no `icmp.Listen`.
- `config` stays dependency-light; `main` maps `config.Server` → `pinger.Target`.

## Conventions worth preserving

- Settings are env-only (viper `AutomaticEnv`, prefix `PULSE_`); the binary refuses to start with one aggregated error keyed by env var name. When adding a setting, keep the `config.Load` structure so a specific parse error wins over ozzo-validation's generic "cannot be blank".
- Pinger state machine: `failThreshold = 3` consecutive failures → down; first success after that → up with downtime reported. `unknown → up` deliberately emits no event (the bot's startup message already lists every server).
- Notifier: `tele` is the package name of `gopkg.in/telebot.v3` (import it as `tele`); `Bot.Start()` returns nothing and blocks until `Stop`. Whitelist middleware drops non-allowlisted senders silently; `/start` and `/status` both reply with the status list.
