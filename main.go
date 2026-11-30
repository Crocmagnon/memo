// Command memo synthesizes each day's activity into Markdown notes and serves them as a calendar.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
		force, web := false, false
		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			switch args[0] {
			case "--force":
				force = true
			case "--web": // started from the page: forced, and one at a time across days
				force, web = true, true
			default:
				fmt.Fprintln(os.Stderr, usage)
				os.Exit(2)
			}
			args = args[1:]
		}
		if web {
			lock, err := os.OpenFile(filepath.Join(cfg.DataDir, ".lock-web"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				log.Fatal(err)
			}
			defer lock.Close()
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				log.Fatal("une synthèse lancée depuis la page est déjà en cours")
			}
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
