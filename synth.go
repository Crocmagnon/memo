package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	proMark   = "=== PRO ==="
	persoMark = "=== PERSO ==="
	empty     = "(rien)"
)

// The digest quotes text the user did not write (logs, commits, colleagues' messages), so claude may
// be prompt-injected: it gets no tool at all (no built-in, no MCP server) and none of the user's
// settings or hooks. It works from the digest alone.

func BuildPrompt(cfg Config, day time.Time, digest, existingPro, existingPerso string) string {
	orEmpty := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return empty
		}
		return s
	}
	return fmt.Sprintf(`Tu tiens le journal de bord quotidien de %[8]s. Rédige en français la synthèse de sa journée du %[1]s, en deux parties : pro et perso.

Règles :
- Classement : le champ "contexte" d'une conversation fait foi quand il vaut pro ou perso. Sinon, tranche d'après le contenu (pro : %[9]s ; perso : %[10]s). Les commandes shell et les commits se classent d'après leur dossier.
- Les synthèses existantes ci-dessous viennent d'un run précédent : CONSERVE toutes leurs informations, corrige seulement ce que les nouvelles données contredisent, et intègre le nouveau. Le format ci-dessous prime toujours sur celui des synthèses existantes : si elles en suivent un autre (sections « Sujets », « Décisions », « PR et tickets », « Machines », ou plusieurs ## pour un même projet), réécris-les entièrement dans ce format, en déplaçant leurs informations dans le détail du sujet concerné.
- Reprends les liens des PR, tickets et pages tels qu'ils apparaissent dans le digest. N'invente aucun lien ni aucune URL : sans lien dans le digest, cite seulement le numéro (ex. api #123, PROJ-456).
- La note se lit en « drilldown » : d'abord très synthétique, puis de plus en plus précise. Format exact de chaque partie (Markdown) :

  # %[1]s — Pro            (ou — Perso)

  <une ou deux phrases : l'essentiel de la journée, très haut niveau>

  ## <Projet ou thème : nom court>

  <UNE phrase courte (moins de 20 mots) : ce qui a été fait ou obtenu>

  <le détail : puces concises, décisions prises, résultats chiffrés, liens Markdown vers les PR et tickets>

  Conversations : [<titre>](/thread/<id>), [<titre>](/thread/<id>)

  Regroupe sous un même ## tout ce qui touche au même projet ou produit (par exemple tous les sujets « Facturation » : son API, son interface, sa documentation, sa base de données).%[11]s Quand un projet couvre plusieurs chantiers distincts, le ## porte la phrase de synthèse du projet, puis chaque chantier est un ### avec la même structure (phrase courte, détail, ligne Conversations) :

  ## <Projet>

  <UNE phrase sur l'ensemble du projet ce jour-là>

  ### <Chantier>

  <UNE phrase courte>

  <le détail>

  Conversations : …

  Un ## par projet, du plus important au moins important ; les petites tâches sans projet vont dans un dernier « ## Divers ». La ligne « Conversations » liste les conversations du digest qui ont nourri le sujet, avec leur champ id tel quel. Pas d'autre niveau de titre que #, ## et ###. Pas de section globale Décisions, PR ou Machines : tout va dans le sujet concerné.
- Si une partie n'a aucune activité et n'avait pas de synthèse existante, écris seulement %[4]s.
- Décris ce que %[8]s a fait et décidé, pas les mécanismes des agents : pas de détail sur les sous-agents, les relectures automatiques ou les relances d'outils, sauf si c'est le sujet du travail. Ignore les conversations méta sans contenu propre (demande de récap de la journée, runs de memo).
- Le détail reste factuel et concis : ce qu'il faut pour retrouver plus tard ce qui a été fait, pas pour le rejouer. Le transcript reste accessible par le lien.
- Ne recopie aucun secret, token ou mot de passe.

Réponds UNIQUEMENT avec ce format exact, sans rien avant ni après :
%[2]s
<synthèse pro>
%[3]s
<synthèse perso>

---
Synthèse pro existante :
%[5]s

---
Synthèse perso existante :
%[6]s

---
%[7]s`, day.Format("2006-01-02"), proMark, persoMark, empty, orEmpty(existingPro), orEmpty(existingPerso), digest, cfg.Name, cfg.ProHints, cfg.PersoHints, projectsHint(cfg.Projects))
}

// projectsHint lists the user's known projects and the repos or themes each one covers, so topics
// are grouped and named the way the user names them.
func projectsHint(projects []string) string {
	if len(projects) == 0 {
		return ""
	}
	return " Projets connus, avec ce qu'ils couvrent (utilise ces noms de projet comme titres ##) : " + strings.Join(projects, " ; ") + "."
}

func ParseOutput(out string) (pro, perso string, err error) {
	_, rest, ok := strings.Cut(out, proMark)
	if !ok {
		return "", "", errors.New("sortie de claude sans " + proMark)
	}
	pro, perso, ok = strings.Cut(rest, persoMark)
	if !ok {
		return "", "", errors.New("sortie de claude sans " + persoMark)
	}
	return strings.TrimSpace(pro), strings.TrimSpace(perso), nil
}

func Run(cfg Config, day time.Time, run Runner, ask Asker) error {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	// One lock per day: runs on different days touch different files and may run in parallel.
	lock, err := os.OpenFile(filepath.Join(cfg.DataDir, ".lock-"+day.Format("2006-01-02")), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("un run est déjà en cours pour ce jour")
	}

	t0 := time.Now()
	log.Printf("run %s : collecte", day.Format("2006-01-02"))
	d, err := Collect(cfg, day, run)
	if err != nil {
		return fmt.Errorf("collecte : %w", err)
	}
	digest := d.Render()
	log.Printf("digest : %d conversations, %d commandes, %d commits, %d caractères", len(d.Conversations), len(d.Shell), len(d.Commits), len(digest))

	// Hourly runs: when nothing happened since the last successful run, don't pay for claude again.
	// The prompt template is hashed too, so a new note format reruns.
	if len(d.Conversations) == 0 && len(d.Shell) == 0 && len(d.Commits) == 0 {
		log.Printf("aucune activité ce jour-là, claude n'est pas appelé")
		return nil
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(BuildPrompt(cfg, day, digest, "", ""))))
	sumPath := filepath.Join(cfg.DataDir, ".digest-"+day.Format("2006-01-02"))
	if prev, err := os.ReadFile(sumPath); err == nil && string(prev) == sum {
		log.Printf("rien de nouveau depuis le dernier run, claude n'est pas appelé")
		return nil
	}

	paths := map[string]string{"pro": DayPath(cfg.DataDir, day, "pro"), "perso": DayPath(cfg.DataDir, day, "perso")}
	existing := map[string]string{}
	for ctx, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		existing[ctx] = string(b)
	}

	t1 := time.Now()
	work, err := os.MkdirTemp(cfg.DataDir, ".claude-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	out, err := ask(work, BuildPrompt(cfg, day, digest, existing["pro"], existing["perso"]))
	if err != nil {
		return fmt.Errorf("claude : %w", err)
	}
	log.Printf("claude : %s", time.Since(t1).Round(time.Second))
	pro, perso, err := ParseOutput(Redact(string(out)))
	if err != nil {
		return err
	}

	for ctx, text := range map[string]string{"pro": pro, "perso": perso} {
		if text == "" || text == empty {
			continue // never create an empty note nor wipe an existing one
		}
		if existing[ctx] != "" {
			// The prompt asks claude to keep everything; a .bak keeps the previous run in case it doesn't.
			// One .bak per run, so a bad run cannot overwrite the last good version.
			if err := writeAtomic(paths[ctx]+"."+time.Now().Format("20060102-150405")+".bak", existing[ctx]); err != nil {
				return err
			}
		}
		if err := writeAtomic(paths[ctx], text+"\n"); err != nil {
			return err
		}
		log.Printf("écrit %s", paths[ctx])
	}
	if err := writeAtomic(sumPath, sum); err != nil {
		return err
	}
	log.Printf("run terminé en %s", time.Since(t0).Round(time.Second))
	return nil
}

// Asker sends a prompt to claude and returns its answer; tests swap it for a fake.
type Asker func(dir, prompt string) ([]byte, error)

// askClaude passes the prompt on stdin: a day's digest exceeds the 128 KiB argv limit.
func askClaude(dir, prompt string) ([]byte, error) {
	cmd := exec.Command("claude", "-p", "--no-session-persistence", "--output-format", "json",
		"--tools", "", "--setting-sources", "", "--permission-mode", "default", "--strict-mcp-config")
	// A private, empty dir: under cron os.TempDir() is the world-writable /tmp, where anyone could drop
	// a CLAUDE.md for claude to pick up as project context.
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return out, fmt.Errorf("%w: %s", err, ee.Stderr)
	}
	if err != nil {
		return out, err
	}
	return claudeResult(out)
}

// claudeResult extracts the answer from claude's JSON output and logs what the run consumed.
func claudeResult(out []byte) ([]byte, error) {
	var r struct {
		Result   string  `json:"result"`
		IsError  bool    `json:"is_error"`
		CostUSD  float64 `json:"total_cost_usd"`
		NumTurns int     `json:"num_turns"`
		Usage    struct {
			Input       int `json:"input_tokens"`
			Output      int `json:"output_tokens"`
			CacheRead   int `json:"cache_read_input_tokens"`
			CacheCreate int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("decoding claude's output: %w", err)
	}
	u := r.Usage
	log.Printf("claude : %d tours, entrée %d (cache lu %d, cache écrit %d), sortie %d, coût API équivalent %.2f $",
		r.NumTurns, u.Input+u.CacheRead+u.CacheCreate, u.CacheRead, u.CacheCreate, u.Output, r.CostUSD)
	if r.IsError {
		return nil, fmt.Errorf("claude: %s", r.Result)
	}
	return []byte(r.Result), nil
}

func writeAtomic(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
