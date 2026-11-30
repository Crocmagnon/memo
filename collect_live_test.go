//go:build live

package main

import (
	"testing"
	"time"
)

func TestCollectLive(t *testing.T) {
	cfg, _ := LoadConfig("/nonexistent")
	day, _ := ParseDay("today", time.Now())
	d, err := Collect(cfg, day, execRunner)
	if err != nil {
		t.Fatal(err)
	}
	out := d.Render()
	t.Logf("%d conversations, %d commandes, %d commits, digest %d caractères", len(d.Conversations), len(d.Shell), len(d.Commits), len(out))
	if len(d.Conversations) == 0 {
		t.Error("aucune conversation aujourd'hui")
	}
}
