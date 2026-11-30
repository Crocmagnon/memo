package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Runner runs an external command and returns its stdout; tests swap it for a fake.
type Runner func(name string, args ...string) ([]byte, error)

func execRunner(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	if name == "atuin" && os.Getenv("ATUIN_SESSION") == "" {
		// atuin refuses to search outside an interactive shell (cron) without a session id.
		cmd.Env = append(os.Environ(), "ATUIN_SESSION="+newSessionID())
	}
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return out, fmt.Errorf("%s: %w: %s", name, ee, ee.Stderr)
	}
	return out, err
}

type Message struct {
	Role, Text string
	At         time.Time
}

type Conversation struct {
	ID, Host, Harness, Cwd, Branch, Title string
	Context                               string // pro, perso, or "" when the cwd does not decide
	Messages                              []Message
}

type Digest struct {
	Day           time.Time
	Conversations []Conversation
	Shell         []string
	Commits       []string
}

// ponytail: fixed truncation limits; make them configurable if a busy day gets cut too hard.
const (
	keepFirst    = 5
	keepLast     = 20
	maxMsgChars  = 2000
	maxShell     = 500
	maxDigestLen = 400_000
)

func Collect(cfg Config, day time.Time, run Runner) (Digest, error) {
	start, end := DayBounds(day)
	d := Digest{Day: day}
	host := func(h string) string {
		if n, ok := cfg.Hosts[h]; ok {
			return n
		}
		return h
	}

	out, err := run("atuin", "threads", "list", "--style", "ndjson")
	if err != nil {
		return d, err
	}
	for line := range bytes.Lines(out) {
		var th struct {
			Harness, Host, Cwd, Title string
			AtuinID                   string    `json:"atuin_id"`
			Branch                    string    `json:"git_branch"`
			ParentKind                string    `json:"parent_kind"`
			Started                   time.Time `json:"started_at"`
			Updated                   time.Time `json:"updated_at"`
		}
		if err := json.Unmarshal(line, &th); err != nil {
			return d, fmt.Errorf("atuin threads list: %w", err)
		}
		if th.ParentKind != "" || !th.Started.Before(end) || th.Updated.Before(start) {
			continue
		}
		out, err := run("atuin", "threads", "show", th.AtuinID, "--style", "ndjson")
		if err != nil {
			return d, err
		}
		msgs := threadMessages(out, start, end, maxMsgChars)
		if len(msgs) == 0 {
			continue
		}
		d.Conversations = append(d.Conversations, Conversation{
			ID: th.AtuinID, Host: host(th.Host), Harness: th.Harness, Cwd: th.Cwd, Branch: th.Branch, Title: th.Title,
			Context: Classify(cfg, th.Cwd), Messages: truncateMessages(msgs),
		})
	}

	out, err = run("atuin", "search", "--filter-mode", "global",
		"--after", start.Format(time.RFC3339), "--before", end.Format(time.RFC3339),
		"--timezone", start.Format("-07:00"), "--reverse",
		"--format", "{time}\t{host}\t{directory}\t{command}")
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 && len(out) == 0 && !strings.Contains(string(ee.Stderr), "rror") {
		err = nil // atuin search exits 1, silently, when nothing matches
	}
	if err != nil {
		return d, err
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 4)
		if len(f) == 4 {
			f[1] = host(f[1])
		}
		d.Shell = append(d.Shell, strings.Join(f, "\t"))
	}
	if len(d.Shell) > maxShell {
		d.Shell = append(d.Shell[:maxShell], fmt.Sprintf("[… %d commandes omises …]", len(d.Shell)-maxShell))
	}

	d.Commits = commits(cfg, start, end, run)
	return d, nil
}

// threadMessages returns the user and assistant text messages of an `atuin threads show` output within [start, end) (zero end: no upper bound),
// each cut to maxChars runes (0: no limit).
func threadMessages(out []byte, start, end time.Time, maxChars int) []Message {
	var msgs []Message
	for line := range bytes.Lines(out) {
		var m struct {
			Kind, Role string
			Timestamp  time.Time
			Content    []struct{ Type, Text string }
		}
		if json.Unmarshal(line, &m) != nil || m.Kind != "message" || (m.Role != "user" && m.Role != "assistant") {
			continue
		}
		if m.Timestamp.Before(start) || (!end.IsZero() && !m.Timestamp.Before(end)) {
			continue
		}
		var parts []string
		for _, c := range m.Content {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				parts = append(parts, c.Text)
			}
		}
		if len(parts) == 0 {
			continue
		}
		text := strings.Join(parts, "\n")
		if r := []rune(text); maxChars > 0 && len(r) > maxChars {
			text = string(r[:maxChars]) + " […]"
		}
		msgs = append(msgs, Message{Role: m.Role, Text: text, At: m.Timestamp})
	}
	return msgs
}

func truncateMessages(msgs []Message) []Message {
	if len(msgs) <= keepFirst+keepLast {
		return msgs
	}
	out := append([]Message{}, msgs[:keepFirst]...)
	out = append(out, Message{Role: "note", Text: fmt.Sprintf("[… %d messages omis …]", len(msgs)-keepFirst-keepLast)})
	return append(out, msgs[len(msgs)-keepLast:]...)
}

func Classify(cfg Config, cwd string) string {
	under := func(roots []string) bool {
		for _, r := range roots {
			if cwd == r || strings.HasPrefix(cwd, r+"/") || (!filepath.IsAbs(r) && strings.Contains(cwd, "/"+r)) {
				return true
			}
		}
		return false
	}
	switch {
	case under(cfg.ProRoots):
		return "pro"
	case under(cfg.PersoRoots):
		return "perso"
	}
	return ""
}

func commits(cfg Config, start, end time.Time, run Runner) []string {
	var repos []string
	root := filepath.Clean(cfg.ProjectsDir)
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		// A worktree's .git is a file; its commits already show up in the main clone's --all.
		if fi, err := os.Stat(filepath.Join(p, ".git")); err == nil {
			if fi.IsDir() {
				repos = append(repos, p)
			}
			return filepath.SkipDir
		}
		if strings.Count(strings.TrimPrefix(p, root), "/") >= 4 {
			return filepath.SkipDir
		}
		return nil
	})
	emails := cfg.GitEmails
	if len(emails) == 0 {
		// Default to the global git identity: never collect everyone's commits.
		if b, err := run("git", "config", "--global", "user.email"); err == nil && strings.TrimSpace(string(b)) != "" {
			emails = []string{strings.TrimSpace(string(b))}
		} else {
			log.Printf("aucun gitEmails configuré ni user.email global : commits ignorés")
			return nil
		}
	}
	var out []string
	for _, repo := range repos {
		args := []string{"-C", repo, "log", "--all", "--since", start.Format(time.RFC3339), "--until", end.Format(time.RFC3339), "--format=%h %s"}
		for _, e := range emails {
			args = append(args, "--author="+e)
		}
		b, err := run("git", args...)
		if err != nil {
			log.Printf("git log %s: %v", repo, err)
			continue
		}
		for line := range strings.Lines(string(b)) {
			out = append(out, repo+": "+strings.TrimSpace(line))
		}
	}
	return out
}

func (d Digest) Render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Activité du %s\n\n## Conversations avec des agents\n", d.Day.Format("2006-01-02"))
	for _, c := range d.Conversations {
		ctx := c.Context
		if ctx == "" {
			ctx = "à déterminer"
		}
		fmt.Fprintf(&b, "\n### %s\nid: %s · machine: %s · agent: %s · dossier: %s · branche: %s · contexte: %s\n", c.Title, shortID(c.ID), c.Host, c.Harness, c.Cwd, c.Branch, ctx)
		for _, m := range c.Messages {
			at := ""
			if !m.At.IsZero() {
				at = m.At.In(Paris).Format("15:04") + " "
			}
			fmt.Fprintf(&b, "- %s%s: %s\n", at, m.Role, m.Text)
		}
	}
	b.WriteString("\n## Commandes shell (heure\tmachine\tdossier\tcommande)\n")
	for _, s := range d.Shell {
		b.WriteString(s + "\n")
	}
	b.WriteString("\n## Commits git (cette machine)\n")
	for _, c := range d.Commits {
		b.WriteString("- " + c + "\n")
	}
	s := Redact(b.String())
	if r := []rune(s); len(r) > maxDigestLen {
		s = string(r[:maxDigestLen]) + "\n[… digest tronqué …]"
	}
	return s
}

// shortID is the 8-char id atuin prints and accepts; the full 32-hex id would be redacted as a secret.
func shortID(id string) string {
	return id[max(0, len(id)-8):]
}

// newSessionID returns a random 32-hex id, the shape atuin uses for $ATUIN_SESSION.
func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
