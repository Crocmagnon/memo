// Command memo synthesizes each day's activity into Markdown notes and serves them as a calendar.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

const usage = "usage: memo run [--force] [today|yesterday|AAAA-MM-JJ] | memo serve"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	confDir := filepath.Join(home, ".config/memo")
	if d := os.Getenv("MEMO_CONFIG_DIR"); d != "" {
		confDir = d
	}
	cfg, err := LoadConfig(filepath.Join(confDir, "config.json"))
	if err != nil {
		log.Fatal(err)
	}
	switch os.Args[1] {
	case "run":
		args := os.Args[2:]
		force := len(args) > 0 && args[0] == "--force"
		if force {
			args = args[1:]
		}
		arg := "today"
		if len(args) > 0 {
			arg = args[0]
		}
		day, err := ParseDay(arg, time.Now())
		if err != nil {
			log.Fatal(err)
		}
		if force {
			// Forget the last digest so claude runs even when nothing changed.
			_ = os.Remove(filepath.Join(cfg.DataDir, ".digest-"+day.Format("2006-01-02")))
		}
		if err := Run(cfg, day, execRunner, askClaude); err != nil {
			log.Fatal(err)
		}
	case "serve":
		if err := Serve(cfg, filepath.Join(confDir, "auth")); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
}
