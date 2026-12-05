package main

import (
	"regexp"
	"strings"
	"unicode"
)

const masked = "[masqué]"

// ponytail: best-effort regexes; a secret in an unusual shape still goes through.
var (
	// Authorization header in a command, JSON or code: the value runs to the closing quote or the end
	// of the line. A quote does not end it when escaped, or followed by a word character (shell
	// concatenation, token="x") or a "+" (Python concatenation).
	authHeader = regexp.MustCompile(`(?i)(authorization\\?["']?\s*[:=]\s*(?:\\?["'])?)((?:\\.|[^"'\n\\]|["']\s*\+\s*["']|["'][^\s"'}])+)`)
	// Scheme alone at the end of a line, the token on the next one.
	authSplit = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:basic|bearer|token|digest|negotiate|ntlm)[ \t]*\n\s*)([^\s"']+)`)
	// Key names: a secret word as the key or its suffix (DB_PASS, PGPASSWORD, consumer_key), not a word
	// merely containing it (bypass, keyboard). Letters before the word are allowed for the long ones only.
	keyValue    = regexp.MustCompile(`(?i)((?:^|[^a-z0-9])(?:[a-z0-9]*(?:password|passwd|secret|token)|(?:[a-z0-9]+[_-])*(?:pass|pwd|key|api[_-]?key))(?:[_-][a-z0-9]+)*(?:\\?["'])?\s*[=:]\s*(?:\\?["'])?)((?:\\[^"']|[^\s"'\\])+)`)
	mysqlPass   = regexp.MustCompile(`(\bmysql\b[^\n]*?\s-p)[^\s]+`)
	loginPass   = regexp.MustCompile(`(\b(?:sshpass|(?:docker|podman|helm)(?:\s+registry)?\s+login)\b[^\n]*?\s(?:-p|--password)\s+)([^\s]+)`)
	passwordArg = regexp.MustCompile(`(\s--password[= ])([^\s]+)`)
	userPass    = regexp.MustCompile(`(\s-u\s+[^\s:]+:)([^\s]+)`)
	urlCreds    = regexp.MustCompile(`(://[^/\s:@]+:)[^/\s@]+@`)
	bearer      = regexp.MustCompile(`(?i)(\bbearer(?:\s|\x{a0}|[:=])+(?:\\?["'])?)([A-Za-z0-9._~+/-]{8,}=*)`)
	vaultToken  = regexp.MustCompile(`\b(?:s|hvs|hvb)\.[A-Za-z0-9]{20,}\b`)
	awsKey      = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	knownPrefix = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{10,}|gh[pousr]_[A-Za-z0-9]{20,}|glpat-[A-Za-z0-9_-]{20,}|xox[abp]-[A-Za-z0-9-]{10,})`)
	longHex     = regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`)
	longBase64  = regexp.MustCompile(`[A-Za-z0-9+/_-]{40,}={0,2}`)
)

// secretLike tells a credential from an ordinary word, number or path: digits and letters mixed,
// or symbols, and not a bare number, a lowercase word, a path or a host:port pair.
func secretLike(v string) bool {
	if v == "" || isNumber(v) || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "-") {
		return false
	}
	hasLetter := strings.IndexFunc(v, unicode.IsLetter) >= 0
	hasOther := strings.IndexFunc(v, func(r rune) bool { return !unicode.IsLower(r) }) >= 0
	return hasLetter && hasOther
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// maskGroup masks the last submatch of re when keep() accepts it, keeping everything before it.
func maskGroup(s string, re *regexp.Regexp, keep func(string) bool) string {
	return re.ReplaceAllStringFunc(s, func(m string) string {
		sub := re.FindStringSubmatch(m)
		v := sub[len(sub)-1]
		if !keep(v) {
			return m
		}
		return strings.TrimSuffix(m, v) + masked
	})
}

func Redact(s string) string {
	s = maskGroup(s, bearer, secretLike)
	s = authSplit.ReplaceAllString(s, "${1}"+masked)
	s = authHeader.ReplaceAllString(s, "${1}"+masked)
	s = maskGroup(s, keyValue, func(v string) bool { return !isNumber(v) && !strings.HasPrefix(v, "/") })
	s = mysqlPass.ReplaceAllString(s, "${1}"+masked)
	s = maskGroup(s, loginPass, func(string) bool { return true })
	s = maskGroup(s, passwordArg, secretLike)
	s = maskGroup(s, userPass, func(v string) bool { return !isNumber(v) })
	s = urlCreds.ReplaceAllString(s, "${1}"+masked+"@")
	s = awsKey.ReplaceAllString(s, masked)
	s = vaultToken.ReplaceAllString(s, masked)
	s = knownPrefix.ReplaceAllString(s, masked)
	s = longHex.ReplaceAllString(s, masked)
	s = longBase64.ReplaceAllStringFunc(s, func(m string) string {
		if !strings.ContainsAny(m, "0123456789") || strings.Count(m, "/") > 2 || strings.Count(m, "-") >= 3 {
			return m // plain words, paths or kebab-case names (branches), not encoded data
		}
		return masked
	})
	return s
}
