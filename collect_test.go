package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func fakeRunner(t *testing.T) Runner {
	return func(name string, args ...string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		switch {
		case strings.HasPrefix(cmd, "atuin threads list"):
			return os.ReadFile("testdata/threads-list.ndjson")
		case strings.HasPrefix(cmd, "atuin threads show aaa1"):
			return os.ReadFile("testdata/thread-show.ndjson")
		case strings.HasPrefix(cmd, "atuin search"):
			return []byte("2026-11-26 10:00:00\tlaptop1\t/home/u\tls -la\n"), nil
		}
		t.Fatalf("commande inattendue : %s", cmd)
		return nil, nil
	}
}

func testConfig(t *testing.T) Config {
	cfg, _ := LoadConfig("/nonexistent")
	cfg.ProRoots = []string{"/home/u/Projects/work"}
	cfg.PersoRoots = []string{"/home/u/Projects/github"}
	cfg.ProjectsDir = t.TempDir()
	cfg.Hosts = map[string]string{"h-desk": "desk", "laptop1": "laptop"}
	cfg.GitEmails = []string{"alice@example.com"}
	return cfg
}

func TestCollectFiltersDay(t *testing.T) {
	day, _ := ParseDay("2026-11-26", time.Now())
	d, err := Collect(testConfig(t), day, fakeRunner(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Conversations) != 1 {
		t.Fatalf("want 1 conversation (sous-agent et vieille exclues), got %d", len(d.Conversations))
	}
	c := d.Conversations[0]
	if c.Host != "desk" || c.Context != "pro" || c.Title != "Fix du service" {
		t.Errorf("métadonnées : %+v", c)
	}
	var texts []string
	for _, m := range c.Messages {
		texts = append(texts, m.Role+":"+m.Text)
	}
	got := strings.Join(texts, "|")
	if got != "user:juste après minuit à Paris, token=abc123secret|assistant:c'est corrigé" {
		t.Errorf("messages : %s", got)
	}
	if len(d.Shell) != 1 || !strings.Contains(d.Shell[0], "laptop") {
		t.Errorf("shell : %v", d.Shell)
	}
}

func TestClassify(t *testing.T) {
	cfg := testConfig(t)
	for cwd, want := range map[string]string{
		"/home/u/Projects/work/x":              "pro",
		"/home/u/Projects/github/Crocmagnon/m": "perso",
		"/home/u/Projects/workfoo":             "",
		"/home/u/trash":                        "",
	} {
		if got := Classify(cfg, cwd); got != want {
			t.Errorf("Classify(%s) = %q, want %q", cwd, got, want)
		}
	}
}

func TestRenderKeepsShortID(t *testing.T) {
	d := Digest{Conversations: []Conversation{{ID: "01a2183e2d827979a54c6627179e60af", Title: "t", Messages: []Message{{Role: "user", Text: "x"}}}}}
	if out := d.Render(); !strings.Contains(out, "id: 179e60af ") {
		t.Error(out)
	}
}

func TestRenderRedacts(t *testing.T) {
	d := Digest{Conversations: []Conversation{{Title: "t", Messages: []Message{{Role: "user", Text: "token=abc123secret"}}}}}
	if out := d.Render(); strings.Contains(out, "abc123secret") {
		t.Error(out)
	}
}

func TestTruncate(t *testing.T) {
	var msgs []Message
	for i := range 100 {
		msgs = append(msgs, Message{Role: "user", Text: fmt.Sprint("m", i)})
	}
	out := truncateMessages(msgs)
	if len(out) != 26 || out[5].Text != "[… 75 messages omis …]" || out[25].Text != "m99" {
		t.Errorf("len=%d out[5]=%q", len(out), out[5].Text)
	}
}

func TestCollectNoShellHistory(t *testing.T) {
	base := fakeRunner(t)
	run := func(name string, args ...string) ([]byte, error) {
		if name == "atuin" && args[0] == "search" {
			return nil, &exec.ExitError{ProcessState: exitStatus1(t)} // atuin search exits 1 when nothing matches
		}
		return base(name, args...)
	}
	day, _ := ParseDay("2026-11-26", time.Now())
	d, err := Collect(testConfig(t), day, run)
	if err != nil || len(d.Shell) != 0 || len(d.Conversations) != 1 {
		t.Fatalf("err=%v shell=%v", err, d.Shell)
	}
}

func TestCollectShellHistoryError(t *testing.T) {
	base := fakeRunner(t)
	run := func(name string, args ...string) ([]byte, error) {
		if name == "atuin" && args[0] == "search" {
			return nil, &exec.ExitError{ProcessState: exitStatus1(t), Stderr: []byte("Error: Failed to find $ATUIN_SESSION in the environment.")}
		}
		return base(name, args...)
	}
	day, _ := ParseDay("2026-11-26", time.Now())
	if _, err := Collect(testConfig(t), day, run); err == nil {
		t.Error("une erreur d'atuin search passe pour une journée sans commande")
	}
}

func exitStatus1(t *testing.T) *os.ProcessState {
	err := exec.Command("false").Run()
	ee, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatal(err)
	}
	return ee.ProcessState
}
