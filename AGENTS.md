# AGENTS.md

Compact guidance for OpenCode agents working in this repo. User-facing docs (env var table, sysctl setup, run instructions) live in `README.md` — keep it in sync when changing settings or behavior.

## Commands

- Build: `go build -o pulse .` (binary at repo root, gitignored)
- Full check: `gofmt -l .` (must print nothing) → `go vet ./...` → `go test ./...`
- One package: `go test ./config/` — one test: `go test -run TestStateMachineTransitions ./probe`
- All unit tests are hermetic: no external network, no ICMP sockets, no fixtures. (portcheck tests bind a loopback listener.) Safe to run anywhere.
- Docker (daemon available in this sandbox): `docker build -t pulse .` then `docker run --rm pulse` — without env vars it must exit 1 with the aggregated `invalid settings:` error; that's the quickest smoke test. Unprivileged ICMP inside containers works via the compose `sysctls:` entry (verified), not host config.

## Environment quirks (this sandbox)

- No system Go. Toolchain is installed at `~/.local/go` (1.27.x, PATH injected via `/etc/sandbox-persistent.sh`). If a shell can't find `go`, use `bash -l -c "go ..."`.
- `api.telegram.org` is firewalled (403): the bot can't be live-tested here. `notifier.New` (which validates the token via getMe) fails with a confusing JSON parse error from the proxy body — that's the proxy, not a code bug.
- Unprivileged ICMP is disabled (`net.ipv4.ping_group_range` = `1 0`, no root): `icmp.ListenPacket("udp4", ...)` returns permission denied. The error path is verified; success paths are covered only by the state-machine unit tests. Don't "fix" these failures.

## Architecture / wiring

- `main.go` wires everything: `config.Load` → `signal.NotifyContext` (SIGINT/SIGTERM) → top-level `errgroup` running `pinger`, `portcheck` and `notifier`.
- `probe` is the shared types package (Target, Event, StateMachine; Port 0 = ICMP check, non-zero = TCP check of that port). Both probe engines feed `probe.Event` into one channel; nothing imports `pinger`/`portcheck` except `main` (and `notifier` imports `portcheck` only for the `Port` const).
- `status.Registry` keeps two independent results per server (ping and port maps behind one lock); every probe result overwrites the whole entry — which is why the state machine must keep returning `DownSince` for as long as a check is down.
- Each per-server probe goroutine opens its own `icmp.PacketConn` (`"udp4"`). The kernel rewrites the echo ID to the socket's port and demultiplexes replies back to the socket (verified in-container), so matching is by sequence only. Invariants — each one was a real bug once: the seq counter must stay `uint16` (the wire field is 16-bit; an int counter desyncs at 65 536 probes, ~23 days at 30s); probe reads must **discard** non-matching datagrams until the deadline (one stale reply otherwise wedges that target permanently with "unmatched ICMP echo reply"); after `recycleThreshold` (6) consecutive failures the endpoint is recreated (fresh ICMP ID → fresh NAT/conntrack state) to escape flows wedged by a connectivity blip. The x/net API is `icmp.ListenPacket` — there is no `icmp.Listen`.
- `portcheck` dials TCP 443 statelessly — no socket identity, so it needs no recycling and, unlike the pinger, is fully testable hermetically (loopback listener; see `portcheck_test.go`).
- `config` stays dependency-light; `main` maps `config.Server` → `probe.Target`.

## Conventions worth preserving

- Settings are env-only (viper `AutomaticEnv`, prefix `PULSE_`); the binary refuses to start with one aggregated error keyed by env var name. When adding a setting, keep the `config.Load` structure so a specific parse error wins over ozzo-validation's generic "cannot be blank".
- The state machine lives in `probe` and serves both engines: `FailThreshold = 3` consecutive failures → down; first success after that → up with downtime reported. `unknown → up` deliberately emits no event (the bot's startup message already lists every server).
- Timestamps render via `cfg.Location` (`PULSE_TZ`, empty = system local); the layout is date+time only — the zone governs the displayed wall clock but is not shown. `/status` renders one merged row per server; the row icon is the worst of the two checks. The `_ "time/tzdata"` blank import lives in `config` on purpose: it guarantees `PULSE_TZ` validation and `time.Local` work inside the minimal container; moving it out breaks zone loading there.
- Notifier: `tele` is the package name of `gopkg.in/telebot.v3` (import it as `tele`); `Bot.Start()` returns nothing and blocks until `Stop`. Whitelist middleware drops non-allowlisted senders silently; `/start` and `/status` both reply with the status list.
