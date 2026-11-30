package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseDay(t *testing.T) {
	now := time.Date(2026, 11, 26, 23, 30, 0, 0, time.UTC) // 00:30 on the 27th in Paris
	cases := map[string]string{"today": "2026-11-27", "yesterday": "2026-11-26", "2026-03-29": "2026-03-29"}
	for in, want := range cases {
		got, err := ParseDay(in, now)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got.Format("2006-01-02") != want || got.Location() != Paris || got.Hour() != 0 {
			t.Errorf("%s: got %v, want %s minuit Paris", in, got, want)
		}
	}
	if _, err := ParseDay("2026-13-01", now); err == nil {
		t.Error("date invalide acceptée")
	}
}

func TestDayBounds(t *testing.T) {
	day, _ := ParseDay("2026-03-29", time.Now())
	start, end := DayBounds(day)
	if d := end.Sub(start); d != 23*time.Hour {
		t.Errorf("29 mars : %v, want 23h", d)
	}
}

func TestDayPath(t *testing.T) {
	day, _ := ParseDay("2026-11-26", time.Now())
	if got := DayPath("/d", day, "pro"); got != "/d/2026/11/2026-11-26.pro.md" {
		t.Error(got)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 21760 || len(cfg.GitEmails) != 0 || cfg.Name == "" || cfg.DataDir == "" || cfg.DataDir[0] != '/' {
		t.Errorf("défauts inattendus : %+v", cfg)
	}
}
