package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config is read from ~/.config/memo/config.json; missing keys keep their defaults.
type Config struct {
	DataDir     string            `json:"dataDir"`
	Listen      string            `json:"listen"` // address memo serve binds
	Port        int               `json:"port"`
	Hosts       map[string]string `json:"hosts"` // atuin host id or hostname → readable name
	ProRoots    []string          `json:"proRoots"`
	PersoRoots  []string          `json:"persoRoots"`
	GitEmails   []string          `json:"gitEmails"`
	ProjectsDir string            `json:"projectsDir"`
	Name        string            `json:"name"`       // whose journal it is, as the notes refer to them
	ProHints    string            `json:"proHints"`   // what marks work content, for the classification
	PersoHints  string            `json:"persoHints"` // what marks personal content
	Hostnames   []string          `json:"hostnames"`  // names the TLS certificate is valid for
	Projects    []string          `json:"projects"`   // "Project: repo, repo…", to group topics under one heading
}

var Paris = mustLoadLocation("Europe/Paris")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

func LoadConfig(path string) (Config, error) {
	cfg := Config{
		DataDir:     "~/memo",
		Listen:      "0.0.0.0",
		Port:        21760,
		ProjectsDir: "~/Projects",
		ProRoots:    []string{"~/Projects/work"},
		PersoRoots:  []string{"~/Projects/github.com", "~/Projects/codeberg.org"},
		Name:        "l'utilisateur",
		ProHints:    "l'entreprise, ses outils internes, ses tickets",
		PersoHints:  "projets open source perso, domotique, machines perso",
		Hostnames:   []string{"localhost"},
	}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return cfg, err
	default:
		if err := json.Unmarshal(b, &cfg); err != nil {
			return cfg, fmt.Errorf("%s: %w", path, err)
		}
	}
	home, _ := os.UserHomeDir()
	expand := func(p string) string {
		if p == "~" || strings.HasPrefix(p, "~/") {
			return filepath.Join(home, p[1:])
		}
		return p
	}
	cfg.DataDir, cfg.ProjectsDir = expand(cfg.DataDir), expand(cfg.ProjectsDir)
	for i := range cfg.ProRoots {
		cfg.ProRoots[i] = expand(cfg.ProRoots[i])
	}
	for i := range cfg.PersoRoots {
		cfg.PersoRoots[i] = expand(cfg.PersoRoots[i])
	}
	return cfg, nil
}

// ParseDay accepts today, yesterday or AAAA-MM-JJ and returns that day's midnight in Paris.
func ParseDay(s string, now time.Time) (time.Time, error) {
	n := now.In(Paris)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, Paris)
	switch s {
	case "today":
		return today, nil
	case "yesterday":
		return today.AddDate(0, 0, -1), nil
	}
	return time.ParseInLocation("2006-01-02", s, Paris)
}

func DayBounds(day time.Time) (start, end time.Time) {
	return day, day.AddDate(0, 0, 1)
}

func DayPath(dataDir string, day time.Time, ctx string) string {
	return filepath.Join(dataDir, day.Format("2006"), day.Format("01"), day.Format("2006-01-02")+"."+ctx+".md")
}
