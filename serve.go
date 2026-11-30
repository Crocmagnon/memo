package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Parse(pageHTML))

var contexts = []string{"pro", "perso"}

type cell struct {
	Day, Href, Class string
	Today, Selected  bool
}

type note struct {
	Ctx, Title string
	Updated    time.Time // last run that wrote the note
	Intro      template.HTML
	Topics     []topic
}

// topic is one "## " section of a note: a one-line summary, then details shown on demand.
type topic struct {
	Title, Summary, Rest template.HTML
	Subs                 []topic // "### " sub-topics of a "## " group
}

type thread struct {
	Title, Host, Cwd, Harness string
	Messages                  []threadMessage
}

type threadMessage struct {
	Role string
	At   time.Time
	HTML template.HTML
}

type hit struct {
	Date, Ctx, Snippet string
}

type view struct {
	Ctx, Month, MonthLabel, Prev, Next, Query, Date string
	Weeks                                           [][]cell
	Notes                                           []note
	Hits                                            []hit
	Searched                                        bool
	Thread                                          *thread
	Running                                         bool   // a run holds the day's lock
	Nonce                                           string // CSP nonce of the page's own script
}

func LoadAuth(path string) (user, pass string, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	if fi.Mode().Perm() != 0o600 {
		return "", "", fmt.Errorf("%s doit être en mode 600 (actuel %o)", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	user, pass, ok := strings.Cut(strings.TrimSpace(string(b)), ":")
	if !ok || user == "" || pass == "" {
		return "", "", fmt.Errorf("%s : format attendu user:password", path)
	}
	return user, pass, nil
}

func Serve(cfg Config, authPath string) error {
	user, pass, err := LoadAuth(authPath)
	if err != nil {
		return err
	}
	cert, err := loadOrCreateCert(filepath.Dir(authPath), cfg.Hostnames)
	if err != nil {
		return fmt.Errorf("loading the TLS certificate: %w", err)
	}
	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Listen, strconv.Itoa(cfg.Port)),
		Handler:           NewHandler(cfg, user, pass, execRunner),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	log.Printf("memo serve sur https://%s", srv.Addr)
	return srv.ListenAndServeTLS("", "")
}

func NewHandler(cfg Config, user, pass string, run Runner) http.Handler {
	return newHandler(cfg, user, pass, run, startRun)
}

// startRun launches `memo run --web <day>` as its own process: the request returns at once, and the
// per-day lock keeps it from overlapping a cron run.
func startRun(day string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "run", "--web", day)
	cmd.Stdout, cmd.Stderr = log.Writer(), log.Writer()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // survives a server restart
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // reap it
	return nil
}

// running tells whether a run currently holds the day's lock.
func running(dataDir string, day time.Time) bool {
	return locked(filepath.Join(dataDir, ".lock-"+day.Format("2006-01-02")))
}

// locked tells whether some process holds the flock on path.
func locked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return false
}

func newHandler(cfg Config, user, pass string, run Runner, start func(day string) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		month := r.URL.Query().Get("month")
		if month == "" {
			http.Redirect(w, r, "/day/"+time.Now().In(Paris).Format("2006-01-02")+"?ctx="+ctxParam(r), http.StatusFound)
			return
		}
		v, err := baseView(cfg, r, month, "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		render(w, r, v)
	})
	mux.HandleFunc("GET /day/{date}", func(w http.ResponseWriter, r *http.Request) {
		day, err := time.ParseInLocation("2006-01-02", r.PathValue("date"), Paris)
		if err != nil {
			http.Error(w, "date invalide", http.StatusBadRequest)
			return
		}
		v, _ := baseView(cfg, r, day.Format("2006-01"), day.Format("2006-01-02"))
		v.Running = running(cfg.DataDir, day)
		for _, ctx := range selected(v.Ctx) {
			b, err := os.ReadFile(DayPath(cfg.DataDir, day, ctx))
			if err != nil {
				continue
			}
			n := parseNote(string(b))
			n.Ctx = ctx
			if fi, err := os.Stat(DayPath(cfg.DataDir, day, ctx)); err == nil {
				n.Updated = fi.ModTime().In(Paris)
			}
			v.Notes = append(v.Notes, n)
		}
		render(w, r, v)
	})
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		v, _ := baseView(cfg, r, "", "")
		v.Query, v.Searched = q, true
		v.Hits = search(cfg.DataDir, q, selected(v.Ctx))
		render(w, r, v)
	})
	mux.HandleFunc("GET /thread/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !threadID.MatchString(id) {
			http.Error(w, "identifiant invalide", http.StatusBadRequest)
			return
		}
		out, err := run("atuin", "threads", "show", id, "--style", "ndjson")
		if err != nil {
			log.Printf("thread %s: %v", id, err)
			http.Error(w, "conversation introuvable", http.StatusNotFound)
			return
		}
		var meta struct{ Title, Host, Cwd, Harness string }
		if first, _, ok := bytes.Cut(out, []byte("\n")); ok {
			_ = json.Unmarshal(first, &meta)
		}
		v, _ := baseView(cfg, r, "", "")
		// Transcripts are served to the browser: everything that may quote a secret goes through Redact.
		t := &thread{Title: Redact(meta.Title), Host: meta.Host, Cwd: Redact(meta.Cwd), Harness: meta.Harness}
		if n, ok := cfg.Hosts[t.Host]; ok {
			t.Host = n
		}
		for _, m := range threadMessages(out, time.Time{}, time.Time{}, 0) {
			t.Messages = append(t.Messages, threadMessage{Role: m.Role, At: m.At.In(Paris), HTML: md(Redact(m.Text))})
		}
		v.Thread = t
		render(w, r, v)
	})
	mux.HandleFunc("POST /day/{date}/run", func(w http.ResponseWriter, r *http.Request) {
		day, err := time.ParseInLocation("2006-01-02", r.PathValue("date"), Paris)
		if err != nil {
			http.Error(w, "date invalide", http.StatusBadRequest)
			return
		}
		if day.After(time.Now().In(Paris)) {
			http.Error(w, "pas de synthèse pour un jour à venir", http.StatusBadRequest)
			return
		}
		date := day.Format("2006-01-02")
		if !running(cfg.DataDir, day) && locked(filepath.Join(cfg.DataDir, ".lock-web")) {
			// One web-started run at a time, whatever the day: a page cannot fan out paid runs.
			http.Error(w, "une synthèse lancée depuis la page est déjà en cours, réessaie dans une minute", http.StatusConflict)
			return
		}
		if !running(cfg.DataDir, day) {
			if err := start(date); err != nil {
				log.Printf("lancement du run %s : %v", date, err)
				http.Error(w, "lancement du run impossible", http.StatusInternalServerError)
				return
			}
			log.Printf("run %s lancé depuis la page", date)
		}
		http.Redirect(w, r, "/day/"+date+"?ctx="+ctxParam(r), http.StatusSeeOther)
	})
	// Rejects cross-site POSTs (Sec-Fetch-Site / Origin): basic auth alone would let any page the
	// browser visits spend the user's Claude quota.
	return basicAuth(user, pass, http.NewCrossOriginProtection().Handler(mux))
}

var orderedListMarker = regexp.MustCompile(`^\d+[.)]`)

var threadID = regexp.MustCompile(`^[0-9a-f]{8,32}$`)

// mdInline renders one line of Markdown without the surrounding <p>. A leading backslash keeps
// block syntax ("1. ", "- ", "> ", "---") from turning a heading into a list, quote or rule.
func mdInline(s string) template.HTML {
	if m := orderedListMarker.FindStringIndex(s); m != nil {
		s = s[:m[1]-1] + `\` + s[m[1]-1:]
	} else if s != "" && strings.ContainsRune("-+*>#=_", rune(s[0])) {
		s = `\` + s
	}
	h := strings.TrimSpace(string(md(s)))
	return template.HTML(strings.TrimSuffix(strings.TrimPrefix(h, "<p>"), "</p>"))
}

// GFM adds tables, strikethrough, task lists and autolinks, which agents use a lot.
var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

func md(s string) template.HTML {
	var buf bytes.Buffer
	_ = markdown.Convert([]byte(s), &buf) // goldmark omits raw HTML by default
	return template.HTML(buf.String())
}

// parseNote splits a note on its headings: "# " is the title, the text before the first "## " the
// intro, each "## " a topic and each "### " a sub-topic of the "## " above it. A topic's first
// paragraph is its summary, the rest its details.
func parseNote(text string) note {
	var n note
	var intro, body []string
	var cur *topic // the "## " or "### " being filled
	var group *topic
	flush := func() {
		if cur == nil {
			return
		}
		cur.Summary, cur.Rest = splitSummary(body)
		if cur != group {
			group.Subs = append(group.Subs, *cur)
		}
		body = nil
	}
	flushGroup := func() {
		flush()
		if group != nil {
			n.Topics = append(n.Topics, *group)
		}
	}
	inCode := false
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
		}
		switch {
		case inCode || strings.HasPrefix(line, "```"):
			if cur == nil {
				intro = append(intro, line)
			} else {
				body = append(body, line)
			}
		case strings.HasPrefix(line, "# ") && n.Title == "" && cur == nil:
			n.Title = strings.TrimPrefix(line, "# ")
		case strings.HasPrefix(line, "## "):
			flushGroup()
			group = &topic{Title: mdInline(strings.TrimPrefix(line, "## "))}
			cur = group
		case strings.HasPrefix(line, "### ") && group != nil:
			flush()
			cur = &topic{Title: mdInline(strings.TrimPrefix(line, "### "))}
		case cur == nil:
			intro = append(intro, line)
		default:
			body = append(body, line)
		}
	}
	flushGroup()
	n.Intro = md(strings.Join(intro, "\n"))
	return n
}

// splitSummary returns the first paragraph (up to a blank line or a code fence) and the rest.
func splitSummary(body []string) (summary, rest template.HTML) {
	i := 0
	for i < len(body) && strings.TrimSpace(body[i]) == "" {
		i++
	}
	j := i
	for j < len(body) && strings.TrimSpace(body[j]) != "" && !strings.HasPrefix(body[j], "```") {
		j++
	}
	return md(strings.Join(body[i:j], "\n")), md(strings.Join(body[j:], "\n"))
}

var mdNoise = regexp.MustCompile("(?m)^#+\\s*|[*`]|\\[([^\\]]*)\\]\\([^)]*\\)")

// plain strips the Markdown syntax that would show up as noise in a search snippet.
func plain(s string) string {
	return mdNoise.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "[") {
			return m[1:strings.Index(m, "](")]
		}
		return ""
	})
}

var (
	failedAuthDelay = time.Second
	authFailures    sync.Mutex
)

type nonceKey struct{}

func newNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func basicAuth(user, pass string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		// Notes may quote attacker-influenced text: no external image or script may load, and no framing.
		// The page's own keyboard script runs under a per-request nonce; nothing a note injects can.
		nonce := newNonce()
		r = r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce))
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'unsafe-inline'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(user)) != 1 || subtle.ConstantTimeCompare([]byte(p), []byte(pass)) != 1 {
			if ok {
				// ponytail: one wrong password at a time, server-wide, each costing a second; caps guessing
				// at 1/s whatever the parallelism. Per-IP lockout if it ever matters.
				authFailures.Lock()
				time.Sleep(failedAuthDelay)
				authFailures.Unlock()
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="memo", charset="UTF-8"`)
			http.Error(w, "authentification requise", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func ctxParam(r *http.Request) string {
	if ctx := r.URL.Query().Get("ctx"); slices.Contains(contexts, ctx) {
		return ctx
	}
	return "all"
}

func selected(ctx string) []string {
	if slices.Contains(contexts, ctx) {
		return []string{ctx}
	}
	return contexts
}

func baseView(cfg Config, r *http.Request, month, date string) (view, error) {
	ctx := ctxParam(r)
	now := time.Now().In(Paris)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, Paris)
	if month != "" {
		m, err := time.ParseInLocation("2006-01", month, Paris)
		if err != nil {
			return view{}, errors.New("mois invalide")
		}
		first = m
	}
	v := view{
		Ctx: ctx, Date: date, Month: first.Format("2006-01"), MonthLabel: fmt.Sprintf("%s %d", months[first.Month()-1], first.Year()),
		Prev: first.AddDate(0, -1, 0).Format("2006-01"), Next: first.AddDate(0, 1, 0).Format("2006-01"),
	}
	// Monday-first grid, padded with empty cells.
	week := make([]cell, (int(first.Weekday())+6)%7)
	for d := first; d.Month() == first.Month(); d = d.AddDate(0, 0, 1) {
		iso := d.Format("2006-01-02")
		c := cell{Day: fmt.Sprint(d.Day()), Href: "/day/" + iso + "?ctx=" + ctx, Class: "day", Today: iso == now.Format("2006-01-02"), Selected: iso == date}
		for _, x := range selected(ctx) {
			if _, err := os.Stat(DayPath(cfg.DataDir, d, x)); err == nil {
				c.Class += " has-" + x
			}
		}
		week = append(week, c)
		if len(week) == 7 {
			v.Weeks, week = append(v.Weeks, week), nil
		}
	}
	if len(week) > 0 {
		v.Weeks = append(v.Weeks, append(week, make([]cell, 7-len(week))...))
	}
	return v, nil
}

var months = []string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}

// ponytail: scans every file on each search; fine for years of daily notes, add an index if it gets slow.
func search(dataDir, q string, ctxs []string) []hit {
	var needle []rune
	for _, r := range q {
		needle = append(needle, unicode.ToLower(r))
	}
	var hits []hit
	_ = filepath.WalkDir(dataDir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			return nil
		}
		date, ctx, ok := strings.Cut(strings.TrimSuffix(e.Name(), ".md"), ".")
		if !ok || !slices.Contains(ctxs, ctx) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		text := []rune(plain(string(b)))
		i := runeIndexFold(text, needle)
		if i < 0 {
			return nil
		}
		from, to := max(0, i-80), min(len(text), i+len(needle)+80)
		hits = append(hits, hit{Date: date, Ctx: ctx, Snippet: "…" + strings.Join(strings.Fields(string(text[from:to])), " ") + "…"})
		return nil
	})
	slices.SortFunc(hits, func(a, b hit) int { return strings.Compare(b.Date+b.Ctx, a.Date+a.Ctx) })
	return hits
}

// runeIndexFold returns the rune index of the first case-insensitive match of needle (already lowercased).
// Lowercasing rune by rune keeps indices aligned with text.
func runeIndexFold(text, needle []rune) int {
	lower := make([]rune, len(text))
	for i, r := range text {
		lower[i] = unicode.ToLower(r)
	}
	i := strings.Index(string(lower), string(needle))
	if i < 0 {
		return -1
	}
	return utf8.RuneCountInString(string(lower)[:i])
}

func render(w http.ResponseWriter, r *http.Request, v view) {
	v.Nonce, _ = r.Context().Value(nonceKey{}).(string)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, v); err != nil {
		log.Printf("render: %v", err)
	}
}
