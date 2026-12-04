// Package config loads and validates Pulse settings from environment
// variables (PULSE_*).
package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/spf13/viper"

	// The embedded IANA database guarantees that PULSE_TZ validation
	// and time.Local work in minimal containers that ship no zoneinfo.
	_ "time/tzdata"
)

// Server is a single monitoring target: an alias used in notifications
// and a host (hostname or IPv4 address) to ping.
type Server struct {
	Alias string
	Host  string
}

// Config is the fully parsed and validated application settings.
type Config struct {
	Token    string         // Telegram bot token (PULSE_TGBOT_TOKEN).
	UserIDs  []int64        // Whitelisted Telegram user IDs (PULSE_TGBOT_USER_IDS).
	Servers  []Server       // Targets to monitor (PULSE_SERVERS).
	Interval time.Duration  // Probe interval (PULSE_INTERVAL, default 30s).
	Location *time.Location // Timestamps' time zone (PULSE_TZ, default: system local).
}

// Load reads the PULSE_* environment variables, parses them into a
// Config and validates it. All problems are reported together in one
// error, keyed by the offending environment variable name.
func Load() (*Config, error) {
	v := viper.New()
	v.SetEnvPrefix("PULSE")
	v.AutomaticEnv()
	v.SetDefault("interval", "30s")

	cfg := &Config{
		Token: strings.TrimSpace(v.GetString("tgbot_token")),
	}
	errs := validation.Errors{}

	// PULSE_TGBOT_TOKEN
	if err := validation.Validate(cfg.Token, validation.Required); err != nil {
		errs["PULSE_TGBOT_TOKEN"] = err
	}

	// PULSE_TGBOT_USER_IDS
	rawUserIDs := strings.TrimSpace(v.GetString("tgbot_user_ids"))
	userIDs, parseErr := parseUserIDs(rawUserIDs)
	cfg.UserIDs = userIDs
	if parseErr != nil {
		errs["PULSE_TGBOT_USER_IDS"] = parseErr
	} else if err := validation.Validate(userIDs, validation.Required, validation.Each(validation.Min(int64(1)))); err != nil {
		errs["PULSE_TGBOT_USER_IDS"] = err
	}

	// PULSE_SERVERS
	rawServers := strings.TrimSpace(v.GetString("servers"))
	servers, parseErr := parseServers(rawServers)
	cfg.Servers = servers
	if parseErr != nil {
		errs["PULSE_SERVERS"] = parseErr
	} else if err := validation.Validate(servers, validation.Required); err != nil {
		errs["PULSE_SERVERS"] = err
	}

	// PULSE_INTERVAL (validated via time.ParseDuration because viper's
	// GetDuration silently returns zero on a malformed value).
	rawInterval := strings.TrimSpace(v.GetString("interval"))
	interval, parseErr := time.ParseDuration(rawInterval)
	cfg.Interval = interval
	if parseErr != nil {
		errs["PULSE_INTERVAL"] = fmt.Errorf("%q is not a valid Go duration string (e.g. 30s, 1m)", rawInterval)
	} else if err := validation.Validate(interval, validation.By(validateInterval)); err != nil {
		errs["PULSE_INTERVAL"] = err
	}

	// PULSE_TZ (optional): IANA time zone for the timestamps in
	// notifications. Empty means the system local zone (the TZ
	// environment variable, or UTC when unset).
	rawTZ := strings.TrimSpace(v.GetString("tz"))
	if err := validation.Validate(rawTZ, validation.By(validateTimezone)); err != nil {
		errs["PULSE_TZ"] = err
	} else if rawTZ == "" {
		cfg.Location = time.Local
	} else if loc, err := time.LoadLocation(rawTZ); err != nil {
		// Unreachable after successful validation; defensive only.
		errs["PULSE_TZ"] = err
	} else {
		cfg.Location = loc
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid settings:\n%v", errs)
	}
	return cfg, nil
}

// validateInterval is an ozzo-validation rule that requires a duration
// of at least one second.
func validateInterval(value any) error {
	d, ok := value.(time.Duration)
	if !ok {
		return errors.New("must be a Go duration string")
	}
	if d < time.Second {
		return errors.New("must be a valid Go duration of at least 1s (e.g. 30s, 1m)")
	}
	return nil
}

// validateTimezone is an ozzo-validation rule that accepts an empty
// value or any IANA time zone name loadable by time.LoadLocation.
func validateTimezone(value any) error {
	name, _ := value.(string)
	if strings.TrimSpace(name) == "" {
		return nil
	}
	if _, err := time.LoadLocation(strings.TrimSpace(name)); err != nil {
		return fmt.Errorf("%q is not a valid IANA time zone (e.g. Europe/Moscow)", name)
	}
	return nil
}

// parseUserIDs parses a comma-separated list of positive Telegram user
// IDs. An empty value yields a nil slice so the Required rule reports
// it as missing.
func parseUserIDs(raw string) ([]int64, error) {
	if raw == "" {
		return nil, nil
	}
	var ids []int64
	for i, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("entry %d is empty", i+1)
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("entry %d (%q): must be an integer", i+1, part)
		}
		if id <= 0 {
			return nil, fmt.Errorf("entry %d (%q): must be positive", i+1, part)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// parseServers parses the "alias=host,alias=host" target list. Aliases
// must be unique.
func parseServers(raw string) ([]Server, error) {
	if raw == "" {
		return nil, nil
	}
	var (
		servers []Server
		seen    = make(map[string]bool)
	)
	for i, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		alias, host, ok := strings.Cut(part, "=")
		alias, host = strings.TrimSpace(alias), strings.TrimSpace(host)
		if !ok || alias == "" || host == "" {
			return nil, fmt.Errorf("entry %d (%q): must be in alias=host form", i+1, part)
		}
		if seen[alias] {
			return nil, fmt.Errorf("entry %d (%q): duplicate alias %q", i+1, part, alias)
		}
		seen[alias] = true
		servers = append(servers, Server{Alias: alias, Host: host})
	}
	return servers, nil
}
