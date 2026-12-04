# Pulse

Pulse is a small daemon that pings a predefined list of servers on a set
interval and notifies you about their status through a Telegram bot.

## Features

- **ICMP ping** probes of every configured server (unprivileged ICMP
  datagram sockets — no root needed on a properly configured Linux host).
- **TCP 443 checks**: every server is additionally probed with a TCP
  connect to port 443 — two independent results per server, reported
  separately. A completed handshake counts as available (plain TCP
  reachability, not TLS/certificate validity).
- **State-change notifications only**: a server is reported when it goes
  *down* (after 3 consecutive failed probes) and when it comes back *up*
  (with the total downtime). No spam in between.
- **`/status` command**: ask the bot for the current server list with
  actual statuses at any time.
- **Local time in messages**: timestamps use a configurable IANA time
  zone (`PULSE_TZ`), not the daemon's UTC.
- **Self-healing probes**: stale replies are discarded instead of
  failing probes, and a wedged flow (NAT/conntrack state lost during a
  connectivity blip) is recovered by recreating the ICMP endpoint.
- **Whitelist**: only the Telegram user IDs listed in the settings can
  talk to the bot and receive notifications.
- **Graceful shutdown**: SIGINT/SIGTERM stop the probes, the update
  receiver, and send a goodbye message before exit.

## Configuration

All settings are provided via environment variables:

| Variable               | Required | Default | Description                                            |
| ---------------------- | -------- | ------- | ------------------------------------------------------ |
| `PULSE_TGBOT_TOKEN`    | yes      | —       | Telegram bot token (create a bot via [@BotFather](https://t.me/BotFather)). |
| `PULSE_TGBOT_USER_IDS` | yes      | —       | Comma-separated whitelist of Telegram user IDs, e.g. `123456789,987654321`. |
| `PULSE_SERVERS`        | yes      | —       | Comma-separated targets in `alias=host` form, e.g. `google=8.8.8.8,router=192.168.1.1`. Aliases must be unique. |
| `PULSE_INTERVAL`       | no       | `30s`   | Probe interval (Go duration string, minimum `1s`).     |
| `PULSE_TZ`             | no       | local   | IANA time zone for the timestamps in bot messages, e.g. `Europe/Moscow`. Empty = the system local zone (`TZ` env or UTC). The zone database is embedded in the binary. |

Example:

```sh
export PULSE_TGBOT_TOKEN="123456:ABC-DEF..."
export PULSE_TGBOT_USER_IDS="123456789"
export PULSE_SERVERS="dns=1.1.1.1,google=google.com,router=192.168.1.1"
export PULSE_INTERVAL="15s"
export PULSE_TZ="Europe/Moscow"
```

> **Note:** every whitelisted user must press **Start** in the bot chat
> at least once, otherwise Telegram refuses bot-initiated messages to
> that user.

## ICMP requirements (Linux)

Pulse uses unprivileged ICMP datagram sockets, so it needs no root — but
the kernel must allow your daemon's group to create ping sockets:

```sh
# Allow all groups to create ping sockets (common default on distros):
sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"
```

Make it permanent by writing the same line to
`/etc/sysctl.d/99-pulse.conf`. Alternatively, run Pulse as root or give
the binary the `cap_net_raw` capability (`setcap cap_net_raw+ep pulse`).

## Build and run

```sh
go build -o pulse .
PULSE_TGBOT_TOKEN="..." PULSE_TGBOT_USER_IDS="..." PULSE_SERVERS="..." ./pulse
```

Send `/status` to the bot to get the current list:

```
Pulse status:
🟢 dns (1.1.1.1): ping up, 443 up, last check 2026-12-04 12:00:05
🔴 web (example.com): ping up, 443 down since 2026-12-04 11:58:00 — dial tcp ...: connect: connection refused
🔴 router (192.168.1.1): ping down since 2026-12-04 11:40:00 — await reply: read udp ...: i/o timeout, 443 up
⚪ google (google.com): not checked yet
```

One merged row per server, with both independent results — the row icon
shows the overall state (red when either check is down). Timestamps
render in the configured `PULSE_TZ` zone, without a zone suffix.

## Docker

The multi-stage `Dockerfile` builds a static binary in `golang:1.27-alpine`
and ships it in a plain `alpine` image (~29 MB) running as the non-root
`pulse` user. The alpine CA bundle is kept so the Telegram API's TLS
certificate can be verified.

The easiest way to run is `docker-compose.yml`:

```sh
# Either export the variables or put them in a .env file next to
# docker-compose.yml (compose reads it automatically):
cat > .env <<'EOF'
PULSE_TGBOT_TOKEN=123456:ABC-DEF...
PULSE_TGBOT_USER_IDS=123456789
PULSE_SERVERS=dns=1.1.1.1,google=google.com
PULSE_TZ=Europe/Moscow
EOF

docker compose up -d --build
```

Compose enforces the required settings: starting without
`PULSE_TGBOT_TOKEN`, `PULSE_TGBOT_USER_IDS` or `PULSE_SERVERS` aborts
with `required variable ... is missing a value`. `PULSE_INTERVAL` (30s)
and `PULSE_TZ` (the container's local zone, UTC by default) are
optional. The binary embeds the IANA time zone database, so
`PULSE_TZ` works without installing `tzdata` in the image.

Two container-level details worth knowing:

- The compose file sets the network-namespace sysctl
  `net.ipv4.ping_group_range=0 2147483647`, which is what allows the
  non-root daemon to open unprivileged ICMP sockets **inside the
  container** — no host sysctl changes needed.
- The container runs with `cap_drop: [ALL]`; no Linux capabilities are
  required.

## Design

- `config` — loads and validates the `PULSE_*` variables (viper +
  ozzo-validation; every problem is reported together).
- `probe` — the types shared by both probe engines: targets, events
  (Port 0 = ICMP ping, non-zero = TCP check of that port) and the
  up/down state machine (3 consecutive failures → down, first success →
  up with downtime reported).
- `pinger` — one goroutine per server under an errgroup; each probe
  sends an ICMP echo and waits with a per-probe timeout (half the
  interval, 1s floor), discarding stale replies until its own arrives.
  Every result is written to a shared status registry; transitions are
  pushed to the notifier as events. After 6 consecutive failures the
  ICMP endpoint is recreated to recover from wedged NAT/conntrack
  state.
- `portcheck` — one goroutine per server dialing TCP 443 with the same
  timeout and state machine; the dial is stateless, so no endpoint
  recycling is needed.
- `status` — concurrency-safe registry with two independent results
  per server (ping and port), shared between the probe engines and the
  bot's `/status` handler.
- `notifier` — telebot-based Telegram bot: long-poll receiver with a
  whitelist middleware, event consumer that broadcasts state changes,
  and the `/status` (and `/start`) command handlers.
- `main` — wiring plus signal handling (`SIGINT`/`SIGTERM`) via
  `signal.NotifyContext` and a top-level `errgroup` running the two
  probe engines and the notifier.
