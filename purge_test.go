package main

import (
	"os"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

func TestParseAge(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"1y":  time.Date(2025, 12, 6, 0, 0, 0, 0, time.UTC),
		"6m":  time.Date(2026, 6, 6, 0, 0, 0, 0, time.UTC),
		"2w":  time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC),
		"90d": time.Date(2026, 9, 7, 0, 0, 0, 0, time.UTC),
	} {
		if got, err := parseAge(in, now); err != nil || !got.Equal(want) {
			t.Errorf("parseAge(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "y", "1", "0d", "-1y", "1h", "xd"} {
		if _, err := parseAge(bad, now); err == nil {
			t.Errorf("parseAge(%q) accepted", bad)
		}
	}
}

func TestSnowflakeAt(t *testing.T) {
	at := time.Date(2025, 12, 6, 0, 0, 0, 0, time.UTC)
	got, err := discordgo.SnowflakeTimestamp(snowflakeAt(at))
	if err != nil || !got.Equal(at) {
		t.Errorf("round trip = %v, %v; want %v", got, err, at)
	}
}

func TestPurgeMatch(t *testing.T) {
	hooks := map[string]bool{"wh": true}
	names := map[string]bool{"Romain": true}
	for _, c := range []struct {
		m    discordgo.Message
		want bool
	}{
		{discordgo.Message{Author: &discordgo.User{ID: "me"}}, true},
		{discordgo.Message{Author: &discordgo.User{ID: "other"}}, false},
		{discordgo.Message{WebhookID: "wh", Author: &discordgo.User{ID: "wh", Username: "Romain"}}, true},
		{discordgo.Message{WebhookID: "wh", Author: &discordgo.User{ID: "wh", Username: "Bob"}}, false},
		{discordgo.Message{WebhookID: "otherhook", Author: &discordgo.User{ID: "otherhook", Username: "Romain"}}, false},
	} {
		if got := purgeMatch(&c.m, "me", hooks, names); got != c.want {
			t.Errorf("purgeMatch(%+v) = %v, want %v", c.m, got, c.want)
		}
	}
}

func TestParseEnv(t *testing.T) {
	t.Setenv("GEKI_T_SET", "kept")
	t.Setenv("GEKI_T_A", "")
	t.Setenv("GEKI_T_B", "")
	parseEnv("# comment\nGEKI_T_A=abc=def\n GEKI_T_B=\"quoted\" \nGEKI_T_SET=overwritten\nnoequals\n")
	for k, want := range map[string]string{"GEKI_T_A": "abc=def", "GEKI_T_B": "quoted", "GEKI_T_SET": "kept"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestPurgeMatchWebhookID(t *testing.T) {
	gatus := &discordgo.Message{WebhookID: "gatus", Author: &discordgo.User{ID: "gatus", Username: "Gatus"}}
	if !purgeMatch(gatus, "gatus", map[string]bool{}, map[string]bool{}) {
		t.Error("message from the --user webhook not matched")
	}
	if purgeMatch(gatus, "me", map[string]bool{}, map[string]bool{}) {
		t.Error("message from another webhook matched")
	}
}
