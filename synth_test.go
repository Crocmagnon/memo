package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseOutput(t *testing.T) {
	pro, perso, err := ParseOutput("blabla\n=== PRO ===\n# a\n\n=== PERSO ===\n# b\n")
	if err != nil || pro != "# a" || perso != "# b" {
		t.Errorf("%q %q %v", pro, perso, err)
	}
	if _, _, err := ParseOutput("=== PRO ===\n# a\n"); err == nil {
		t.Error("délimiteur PERSO manquant accepté")
	}
}

func TestBuildPromptIncludesExisting(t *testing.T) {
	day, _ := ParseDay("2026-11-26", time.Now())
	cfg := testConfig(t)
	cfg.Name = "Alice"
	cfg.Projects = []string{"Facturation : billing-api, billing-ui"}
	p := BuildPrompt(cfg, day, "DIGEST", "ANCIEN PRO", "ANCIEN PERSO")
	for _, s := range []string{"DIGEST", "ANCIEN PRO", "ANCIEN PERSO", "2026-11-26", "Alice", cfg.ProHints, "Facturation : billing-api, billing-ui"} {
		if !strings.Contains(p, s) {
			t.Errorf("prompt sans %q", s)
		}
	}
}

func fakeAsker(out string) Asker {
	return func(string, string) ([]byte, error) { return []byte(out), nil }
}

func TestRunKeepsFileOnEmpty(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	persoPath := DayPath(cfg.DataDir, day, "perso")
	os.MkdirAll(filepath.Dir(persoPath), 0o755)
	os.WriteFile(persoPath, []byte("perso existant"), 0o644)

	if err := Run(cfg, day, fakeRunner(t), fakeAsker("=== PRO ===\n# nouveau pro\n=== PERSO ===\n(rien)\n")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(persoPath); string(b) != "perso existant" {
		t.Errorf("perso modifié : %q", b)
	}
	if b, _ := os.ReadFile(DayPath(cfg.DataDir, day, "pro")); string(b) != "# nouveau pro\n" {
		t.Errorf("pro : %q", b)
	}
}

func TestRunEmptyCreatesNothing(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	if err := Run(cfg, day, fakeRunner(t), fakeAsker("=== PRO ===\n(rien)\n=== PERSO ===\n(rien)\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(DayPath(cfg.DataDir, day, "pro")); err == nil {
		t.Error("fichier pro créé pour (rien)")
	}
}

func TestRunMalformedOutput(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	proPath := DayPath(cfg.DataDir, day, "pro")
	os.MkdirAll(filepath.Dir(proPath), 0o755)
	os.WriteFile(proPath, []byte("pro existant"), 0o644)
	if err := Run(cfg, day, fakeRunner(t), fakeAsker("désolé, je ne peux pas")); err == nil {
		t.Error("sortie mal formée acceptée")
	}
	if b, _ := os.ReadFile(proPath); string(b) != "pro existant" {
		t.Errorf("pro modifié : %q", b)
	}
}

func TestRunLocked(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	f, _ := os.Create(filepath.Join(cfg.DataDir, ".lock-2026-11-26"))
	defer f.Close()
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	day, _ := ParseDay("2026-11-26", time.Now())
	err := Run(cfg, day, fakeRunner(t), fakeAsker(""))
	if err == nil || !strings.Contains(err.Error(), "déjà en cours") {
		t.Errorf("même jour : err = %v", err)
	}
	other, _ := ParseDay("2026-11-25", time.Now())
	if err := Run(cfg, other, fakeRunner(t), fakeAsker("=== PRO ===\n(rien)\n=== PERSO ===\n(rien)")); err != nil {
		t.Errorf("un autre jour est bloqué : %v", err)
	}
}

func TestClaudeResult(t *testing.T) {
	out, err := claudeResult([]byte(`{"result":"=== PRO ===\nx","is_error":false,"total_cost_usd":1.5,"num_turns":3,"usage":{"input_tokens":10,"output_tokens":20}}`))
	if err != nil || string(out) != "=== PRO ===\nx" {
		t.Errorf("%q %v", out, err)
	}
	if _, err := claudeResult([]byte(`{"result":"quota dépassé","is_error":true}`)); err == nil {
		t.Error("is_error ignoré")
	}
}

func TestRunGivesClaudePrivateDir(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	var got string
	ask := func(dir, _ string) ([]byte, error) {
		got = dir
		fi, err := os.Stat(dir)
		if err != nil || fi.Mode().Perm() != 0o700 || !strings.HasPrefix(dir, cfg.DataDir) {
			t.Errorf("dossier de claude %s : %v %v", dir, fi, err)
		}
		return []byte("=== PRO ===\n# a\n=== PERSO ===\n(rien)"), nil
	}
	if err := Run(cfg, day, fakeRunner(t), ask); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got); err == nil {
		t.Error("dossier de claude laissé derrière")
	}
	_ = os.Remove(filepath.Join(cfg.DataDir, ".digest-2026-11-26")) // force a second claude call
	if err := Run(cfg, day, fakeRunner(t), ask); err != nil {
		t.Fatal(err)
	}
	baks, _ := filepath.Glob(DayPath(cfg.DataDir, day, "pro") + ".*.bak")
	if len(baks) != 1 {
		t.Errorf(".bak : %v", baks)
	}
}

func TestRunSkipsUnchangedDigest(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	calls := 0
	ask := func(string, string) ([]byte, error) {
		calls++
		return []byte("=== PRO ===\n# a\n=== PERSO ===\n(rien)"), nil
	}
	for range 2 {
		if err := Run(cfg, day, fakeRunner(t), ask); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Errorf("claude appelé %d fois pour un digest inchangé", calls)
	}
}

func TestRunSkipsEmptyDay(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	empty := func(name string, args ...string) ([]byte, error) {
		if name == "atuin" && args[0] == "search" {
			return nil, &exec.ExitError{ProcessState: exitStatus1(t)}
		}
		return nil, nil // no thread, no commit
	}
	ask := func(string, string) ([]byte, error) {
		t.Error("claude appelé pour une journée vide")
		return nil, nil
	}
	if err := Run(cfg, day, empty, ask); err != nil {
		t.Fatal(err)
	}
}
