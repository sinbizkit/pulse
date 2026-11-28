# Pulse

Pulse is a small daemon that pings a predefined list of servers on a set
interval and notifies you about their status through a Telegram bot.

## Features

- **ICMP ping** probes of every configured server (unprivileged ICMP
  datagram sockets — no root needed on a properly configured Linux host).
- **State-change notifications only**: a server is reported when it goes
  *down* (after 3 consecutive failed probes) and when it comes back *up*
  (with the total downtime). No spam in between.
- **`/status` command**: ask the bot for the current server list with
  actual statuses at any time.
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

Example:

```sh
export PULSE_TGBOT_TOKEN="123456:ABC-DEF..."
export PULSE_TGBOT_USER_IDS="123456789"
export PULSE_SERVERS="dns=1.1.1.1,google=google.com,router=192.168.1.1"
export PULSE_INTERVAL="15s"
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
🟢 dns (1.1.1.1): up, last check 12:00:05
🔴 router (192.168.1.1): down since 11:58 — await reply: read udp4 ...: i/o timeout
⚪ google (google.com): not checked yet
```

## Design

- `config` — loads and validates the `PULSE_*` variables (viper +
  ozzo-validation; every problem is reported together).
- `pinger` — one goroutine per server under an errgroup; each probe
  sends an ICMP echo and waits with a per-probe timeout (half the
  interval, 1s floor). Every result is written to a shared status
  registry; transitions are pushed to the notifier as events.
- `status` — concurrency-safe alias → status registry shared between
  the pinger and the bot's `/status` handler.
- `notifier` — telebot-based Telegram bot: long-poll receiver with a
  whitelist middleware, event consumer that broadcasts state changes,
  and the `/status` (and `/start`) command handlers.
- `main` — wiring plus signal handling (`SIGINT`/`SIGTERM`) via
  `signal.NotifyContext` and a top-level `errgroup`.
