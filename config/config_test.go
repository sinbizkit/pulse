package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoadMissingAll(t *testing.T) {
	_, err := Load()
	if err == nil {
		t.Fatal("expected an error when no variables are set")
	}
	for _, key := range []string{"PULSE_TGBOT_TOKEN", "PULSE_TGBOT_USER_IDS", "PULSE_SERVERS"} {
		if want := key + ":"; !contains(err.Error(), want) {
			t.Errorf("error should mention %s, got: %v", key, err)
		}
	}
}

func TestLoadValid(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10, 20")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1,google=google.com")
	t.Setenv("PULSE_INTERVAL", "15s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Token != "123:abc" {
		t.Errorf("Token = %q", cfg.Token)
	}
	if len(cfg.UserIDs) != 2 || cfg.UserIDs[0] != 10 || cfg.UserIDs[1] != 20 {
		t.Errorf("UserIDs = %v", cfg.UserIDs)
	}
	wantServers := []Server{{Alias: "dns", Host: "1.1.1.1"}, {Alias: "google", Host: "google.com"}}
	if len(cfg.Servers) != 2 {
		t.Fatalf("Servers = %v", cfg.Servers)
	}
	for i, s := range wantServers {
		if cfg.Servers[i] != s {
			t.Errorf("Servers[%d] = %v, want %v", i, cfg.Servers[i], s)
		}
	}
	if cfg.Interval != 15*time.Second {
		t.Errorf("Interval = %v", cfg.Interval)
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Interval != 30*time.Second {
		t.Errorf("Interval = %v, want the 30s default", cfg.Interval)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10, oops")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1,dns=2.2.2.2")
	t.Setenv("PULSE_INTERVAL", "bogus")

	_, err := Load()
	if err == nil {
		t.Fatal("expected an error")
	}
	msg := err.Error()
	for _, want := range []string{
		`entry 2 ("oops"): must be an integer`,
		`duplicate alias "dns"`,
		`is not a valid Go duration string`,
	} {
		if !contains(msg, want) {
			t.Errorf("error should contain %q, got: %v", want, msg)
		}
	}
}

func TestLoadIntervalTooSmall(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1")
	t.Setenv("PULSE_INTERVAL", "500ms")

	_, err := Load()
	if err == nil {
		t.Fatal("expected an error for a sub-second interval")
	}
	if !contains(err.Error(), "at least 1s") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestLoadTimezone(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1")
	t.Setenv("PULSE_TZ", "Europe/Moscow")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := cfg.Location.String(), "Europe/Moscow"; got != want {
		t.Errorf("Location = %v, want %v", got, want)
	}
}

func TestLoadTimezoneDefaultAndInvalid(t *testing.T) {
	t.Setenv("PULSE_TGBOT_TOKEN", "123:abc")
	t.Setenv("PULSE_TGBOT_USER_IDS", "10")
	t.Setenv("PULSE_SERVERS", "dns=1.1.1.1")

	// Unset: fall back to the system local zone.
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Location != time.Local {
		t.Errorf("default Location = %v, want time.Local", cfg.Location)
	}

	// Invalid zone names are rejected with a specific message.
	t.Setenv("PULSE_TZ", "Mars/Olympus_Mons")
	_, err = Load()
	if err == nil {
		t.Fatal("expected an error for an invalid time zone")
	}
	if !contains(err.Error(), "not a valid IANA time zone") {
		t.Errorf("unexpected error: %v", err)
	}
}

func contains(s, substr string) bool {
	return strings.Contains(s, substr)
}
