package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testServer(t *testing.T) *httptest.Server {
	failedAuthDelay = 0
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	for ctx, text := range map[string]string{
		"pro":   "# 2026-11-26 — Pro\n\nJournée facturation.\n\n## Facturation\n\nDesign de **billing-api** finalisé.\n\n- détail profond du design\n\nConversations : [Fix](/thread/aaa1)\n",
		"perso": "# 2026-11-26 — Perso\n\n- réglé la domotique du salon\n<script>alert(1)</script>\n",
	} {
		p := DayPath(cfg.DataDir, day, ctx)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o600)
	}
	srv := httptest.NewServer(NewHandler(cfg, "alice", "secret", fakeRunner(t)))
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, path, user, pass string) (int, string) {
	req, _ := http.NewRequest("GET", srv.URL+path, nil)
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestAuthRequired(t *testing.T) {
	srv := testServer(t)
	for _, p := range []string{"/", "/day/2026-11-26", "/search?q=x", "/thread/0123456789abcdef0123456789abcdef"} {
		if code, _ := get(t, srv, p, "", ""); code != 401 {
			t.Errorf("%s sans auth : %d", p, code)
		}
		if code, _ := get(t, srv, p, "alice", "faux"); code != 401 {
			t.Errorf("%s mauvais mdp : %d", p, code)
		}
	}
}

func TestDay(t *testing.T) {
	srv := testServer(t)
	code, body := get(t, srv, "/day/2026-11-26", "alice", "secret")
	if code != 200 || !strings.Contains(body, "<strong>billing-api</strong>") || !strings.Contains(body, "domotique") {
		t.Fatalf("%d %s", code, body)
	}
	if strings.Contains(body, "<script>alert(1)") {
		t.Error("HTML brut du markdown rendu tel quel")
	}
	_, body = get(t, srv, "/day/2026-11-26?ctx=perso", "alice", "secret")
	if strings.Contains(body, "billing-api") {
		t.Error("filtre perso montre le pro")
	}
}

func TestDayInvalid(t *testing.T) {
	srv := testServer(t)
	for _, p := range []string{"/day/..%2f..%2fetc", "/day/2026-99-01"} {
		if code, _ := get(t, srv, p, "alice", "secret"); code != 400 {
			t.Errorf("%s : %d", p, code)
		}
	}
}

func TestSearch(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/search?q=DOMOTIQUE", "alice", "secret")
	if !strings.Contains(body, "2026-11-26") || !strings.Contains(body, "domotique du salon") {
		t.Errorf("recherche : %s", body)
	}
	_, body = get(t, srv, "/search?q=domotique&ctx=pro", "alice", "secret")
	if strings.Contains(body, "salon") {
		t.Error("filtre pro ignoré")
	}
	_, body = get(t, srv, "/search?q=%3Cscript%3E", "alice", "secret")
	if strings.Contains(body, "<script>") {
		t.Error("terme ou extrait non échappé")
	}
}

func TestMonthDots(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/?month=2026-11", "alice", "secret")
	if !strings.Contains(body, `href="/day/2026-11-26?ctx=all" class="day has-pro has-perso`) {
		t.Errorf("pastilles absentes : %s", body)
	}
}

func TestLoadAuthPerm(t *testing.T) {
	p := filepath.Join(t.TempDir(), "auth")
	os.WriteFile(p, []byte("alice:secret\n"), 0o644)
	if _, _, err := LoadAuth(p); err == nil {
		t.Error("mode 0644 accepté")
	}
	os.Chmod(p, 0o600)
	if u, pw, err := LoadAuth(p); err != nil || u != "alice" || pw != "secret" {
		t.Errorf("%q %q %v", u, pw, err)
	}
}

func TestDayDrilldown(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/day/2026-11-26?ctx=pro", "alice", "secret")
	sum := strings.Index(body, "<summary>")
	if sum < 0 || !strings.Contains(body[sum:], "Facturation") || !strings.Contains(body[sum:], "<strong>billing-api</strong>") {
		t.Fatalf("résumé absent : %s", body)
	}
	rest := strings.Index(body, `class="rest"`)
	if rest < sum || !strings.Contains(body[rest:], "détail profond") || !strings.Contains(body[rest:], `href="/thread/aaa1"`) {
		t.Errorf("détail hors du repli : %s", body)
	}
}

func TestSearchSnippetPlain(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/search?q=billing", "alice", "secret")
	if strings.Contains(body, "## ") || strings.Contains(body, "**") {
		t.Errorf("markdown dans l'extrait : %s", body)
	}
}

func TestThread(t *testing.T) {
	srv := testServer(t)
	code, body := get(t, srv, "/thread/aaa1aaa1aaa1aaa1aaa1aaa1aaa1aaa1", "alice", "secret")
	if code != 200 || !strings.Contains(body, "question de la veille") || !strings.Contains(body, "est corrigé") || strings.Contains(body, "abc123secret") || !strings.Contains(body, "26/11 00:30") {
		t.Errorf("%d %s", code, body)
	}
	if code, _ := get(t, srv, "/thread/..%2fetc", "alice", "secret"); code != 400 {
		t.Errorf("id invalide : %d", code)
	}
}

func TestParseNoteCodeBlock(t *testing.T) {
	n := parseNote("# T\n\n## A\n\nRésumé.\n\n```sh\n## pas un titre\n\nsuite\n```\n")
	if len(n.Topics) != 1 {
		t.Fatalf("%d sujets", len(n.Topics))
	}
	if !strings.Contains(string(n.Topics[0].Rest), "## pas un titre") || strings.Contains(string(n.Topics[0].Summary), "pre") {
		t.Errorf("summary=%q rest=%q", n.Topics[0].Summary, n.Topics[0].Rest)
	}
}

func TestSearchHitKeepsFilter(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/search?q=domotique", "alice", "secret")
	if !strings.Contains(body, `href="/day/2026-11-26?ctx=all#perso"`) {
		t.Errorf("le lien du résultat change le filtre : %s", body)
	}
}

func TestRootRedirectsToToday(t *testing.T) {
	srv := testServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/?ctx=perso", nil)
	req.SetBasicAuth("alice", "secret")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	want := "/day/" + time.Now().In(Paris).Format("2006-01-02") + "?ctx=perso"
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
		t.Errorf("%d %s, want %s", resp.StatusCode, resp.Header.Get("Location"), want)
	}
}

func TestMarkdownTable(t *testing.T) {
	h := string(md("| a | b |\n|---|---|\n| 1 | 2 |\n"))
	if !strings.Contains(h, "<table>") {
		t.Errorf("tableau non rendu : %s", h)
	}
}

func TestMdInlineBlockSyntax(t *testing.T) {
	for in, want := range map[string]string{
		"Renovate `requests/v2`": "Renovate <code>requests/v2</code>",
		"1. Foo":                 "1. Foo",
		"- foo":                  "- foo",
		"> x":                    "&gt; x",
	} {
		if got := string(mdInline(in)); got != want {
			t.Errorf("mdInline(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	srv := testServer(t)
	req, _ := http.NewRequest("GET", srv.URL+"/day/2026-11-26", nil)
	req.SetBasicAuth("alice", "secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP : %q", csp)
	}
}

func TestParseNoteGroups(t *testing.T) {
	n := parseNote("# T\n\nIntro.\n\n## Facturation\n\nTrois chantiers.\n\n### Relances\n\nDesign poussé.\n\n- détail R\n\n### Base de données\n\nBench fait.\n\n## Divers\n\nPetites choses.\n\n- d\n")
	if len(n.Topics) != 2 {
		t.Fatalf("%d sujets", len(n.Topics))
	}
	g := n.Topics[0]
	if len(g.Subs) != 2 || !strings.Contains(string(g.Summary), "Trois chantiers") {
		t.Fatalf("groupe : %+v", g)
	}
	if !strings.Contains(string(g.Subs[0].Summary), "Design poussé") || !strings.Contains(string(g.Subs[0].Rest), "détail R") {
		t.Errorf("sous-sujet : %+v", g.Subs[0])
	}
	if strings.Contains(string(g.Rest), "Redondance") {
		t.Error("les sous-sujets fuient dans le détail du groupe")
	}
	if len(n.Topics[1].Subs) != 0 || !strings.Contains(string(n.Topics[1].Rest), "<li>d</li>") {
		t.Errorf("sujet simple : %+v", n.Topics[1])
	}
}

func TestScriptNonce(t *testing.T) {
	srv := testServer(t)
	nonces := map[string]bool{}
	for range 2 {
		req, _ := http.NewRequest("GET", srv.URL+"/day/2026-11-26", nil)
		req.SetBasicAuth("alice", "secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		m := regexp.MustCompile(`script-src 'nonce-([A-Za-z0-9_-]+)'`).FindStringSubmatch(resp.Header.Get("Content-Security-Policy"))
		if m == nil {
			t.Fatalf("CSP sans nonce : %s", resp.Header.Get("Content-Security-Policy"))
		}
		if !strings.Contains(string(b), `<script nonce="`+m[1]+`">`) {
			t.Errorf("le script de la page ne porte pas le nonce %s", m[1])
		}
		nonces[m[1]] = true
	}
	if len(nonces) != 2 {
		t.Error("le nonce est réutilisé d'une requête à l'autre")
	}
}

func TestDayShowsUpdateTime(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	day, _ := ParseDay("2026-11-26", time.Now())
	p := DayPath(cfg.DataDir, day, "pro")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("# T\n\nIntro.\n"), 0o600)
	when := time.Date(2026, 11, 26, 16, 1, 0, 0, time.UTC) // 17:01 in Paris
	os.Chtimes(p, when, when)
	failedAuthDelay = 0
	srv := httptest.NewServer(NewHandler(cfg, "alice", "secret", fakeRunner(t)))
	defer srv.Close()
	_, body := get(t, srv, "/day/2026-11-26", "alice", "secret")
	if !strings.Contains(body, "26/11 · 17:01") || !strings.Contains(body, `datetime="2026-11-26T17:01:00&#43;01:00"`) {
		t.Errorf("horodatage absent : %s", body)
	}
}

func TestRerunDay(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	failedAuthDelay = 0
	var started []string
	run := func(name string, args ...string) ([]byte, error) {
		started = append(started, name+" "+strings.Join(args, " "))
		return nil, nil
	}
	srv := httptest.NewServer(newHandler(cfg, "alice", "secret", fakeRunner(t), func(day string) error {
		_, err := run("memo", "run", day)
		return err
	}))
	defer srv.Close()

	post := func(path string, header map[string]string) *http.Response {
		req, _ := http.NewRequest("POST", srv.URL+path, nil)
		req.SetBasicAuth("alice", "secret")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	if resp := post("/day/2026-11-26/run?ctx=pro", map[string]string{"Sec-Fetch-Site": "cross-site"}); resp.StatusCode != http.StatusForbidden || len(started) != 0 {
		t.Errorf("requête cross-site acceptée : %d %v", resp.StatusCode, started)
	}
	resp := post("/day/2026-11-26/run?ctx=pro", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/day/2026-11-26?ctx=pro" {
		t.Errorf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if len(started) != 1 || !strings.HasSuffix(started[0], "run 2026-11-26") {
		t.Errorf("run lancé : %v", started)
	}
	if resp := post("/day/..%2fx/run", nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("date invalide : %d", resp.StatusCode)
	}
}

func TestDayShowsRunInProgress(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	f, _ := os.Create(filepath.Join(cfg.DataDir, ".lock-2026-11-26"))
	defer f.Close()
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	failedAuthDelay = 0
	srv := httptest.NewServer(NewHandler(cfg, "alice", "secret", fakeRunner(t)))
	defer srv.Close()
	_, body := get(t, srv, "/day/2026-11-26", "alice", "secret")
	if !strings.Contains(body, "Synthèse en cours") || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Error("run en cours non signalé")
	}
	_, body = get(t, srv, "/day/2026-11-25", "alice", "secret")
	if strings.Contains(body, "Synthèse en cours") || !strings.Contains(body, `action="/day/2026-11-25/run`) {
		t.Error("un autre jour affiche le run en cours, ou n'a pas de bouton")
	}
}

func TestRerunLimits(t *testing.T) {
	cfg := testConfig(t)
	cfg.DataDir = t.TempDir()
	failedAuthDelay = 0
	started := 0
	srv := httptest.NewServer(newHandler(cfg, "alice", "secret", fakeRunner(t), func(string) error { started++; return nil }))
	defer srv.Close()
	post := func(path string) int {
		req, _ := http.NewRequest("POST", srv.URL+path, nil)
		req.SetBasicAuth("alice", "secret")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	future := time.Now().In(Paris).AddDate(0, 0, 2).Format("2006-01-02")
	if code := post("/day/" + future + "/run"); code != http.StatusBadRequest || started != 0 {
		t.Errorf("date future : %d, %d runs", code, started)
	}
	// A web-started run on another day holds the global web lock.
	f, _ := os.Create(filepath.Join(cfg.DataDir, ".lock-web"))
	defer f.Close()
	syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	if code := post("/day/2026-11-20/run"); code != http.StatusConflict || started != 0 {
		t.Errorf("deuxième run web : %d, %d runs", code, started)
	}
}

func TestFavicon(t *testing.T) {
	srv := testServer(t)
	_, body := get(t, srv, "/day/2026-11-26", "alice", "secret")
	if !strings.Contains(body, `<link rel="icon" href="data:image/svg+xml,`) || strings.Contains(body, "ZgotmplZ") {
		t.Error("favicon absent ou neutralisé par html/template")
	}
}
