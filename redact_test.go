package main

import (
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	cases := map[string]string{
		`curl -H "Authorization: Bearer abc.def"`:           `curl -H "Authorization: [masqué]"`,
		`export GITHUB_TOKEN=ghp_xxxxxxxxxxxxxxxxxxxx`:      `export GITHUB_TOKEN=[masqué]`,
		`mysql -u root -pS3cret db`:                         `mysql -u root -p[masqué] db`,
		`password: hunter2`:                                 `password: [masqué]`,
		`key sk-ant-api03-abcdefghijklmnop`:                 `key [masqué]`,
		`sha 0123456789abcdef0123456789abcdef01234567`:      `sha [masqué]`,
		`blob QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWZn`: `blob [masqué]`,
		`curl -u admin:hunter2 https://x`:                   `curl -u admin:[masqué] https://x`,
		`git clone https://bob:S3cretPass@host/r.git`:       `git clone https://bob:[masqué]@host/r.git`,
		`sshpass -p S3cret ssh host`:                        `sshpass -p [masqué] ssh host`,
		`docker login -u me -p S3cret reg`:                  `docker login -u me -p [masqué] reg`,
		`psql --password S3cret`:                            `psql --password [masqué]`,
		`export DB_PASS=abc`:                                `export DB_PASS=[masqué]`,
		`pass: abc`:                                         `pass: [masqué]`,
		`Bearer abcdefghij123456`:                           `Bearer [masqué]`,
		`aws AKIAIOSFODNN7EXAMPLE`:                          `aws [masqué]`,
		`export PGPASSWORD=Hunter2x`:                        `export PGPASSWORD=[masqué]`,
		`MYSQL_PWD=abc123 mysql`:                            `MYSQL_PWD=[masqué] mysql`,
		`export DBPASSWORD=s3cr3t`:                          `export DBPASSWORD=[masqué]`,
		`curl -u admin:hunter https://x`:                    `curl -u admin:[masqué] https://x`,
		`VAULT_TOKEN=s.AbCdEfGhIjKlMnOpQrStUvWx`:            `VAULT_TOKEN=[masqué]`,
		`vault login s.AbCdEfGhIjKlMnOpQrStUvWx`:            `vault login [masqué]`,
		`consumer_key: 'Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z'`:  `consumer_key: '[masqué]'`,
		// unchanged
		`ssh -p 2222 host`:              `ssh -p 2222 host`,
		`keyboard: azerty`:              `keyboard: azerty`,
		`monkey=banana`:                 `monkey=banana`,
		`docker run -p 8080:80 img`:     `docker run -p 8080:80 img`,
		`docker compose -p myproj up`:   `docker compose -p myproj up`,
		`docker run -u 1000:1000 img`:   `docker run -u 1000:1000 img`,
		`the --password flag`:           `the --password flag`,
		`passed: 12`:                    `passed: 12`,
		`bypass=true`:                   `bypass=true`,
		`pwd: /home/u`:                  `pwd: /home/u`,
		`max_tokens=4096`:               `max_tokens=4096`,
		`Bearer authentication is used`: `Bearer authentication is used`,
		`git switch fix/retry-timeout-on-kafka-consumer-123`: `git switch fix/retry-timeout-on-kafka-consumer-123`,
		`git log -p`:                              `git log -p`,
		`password reset flow is fixed`:            `password reset flow is fixed`,
		`https://git.example.com/projects/X`:      `https://git.example.com/projects/X`,
		`git commit -m "fix password reset flow"`: `git commit -m "fix password reset flow"`,
		`git show 0123abc4`:                       `git show 0123abc4`,
		`id 3f2504e0-4f89-11d3-9a0c-0305e82c3301`: `id 3f2504e0-4f89-11d3-9a0c-0305e82c3301`,
		`mysql -u root -p db`:                     `mysql -u root -p db`,
	}
	for in, want := range cases {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// Each shape must hide "S3cr3t", even when the context (shell quotes, JSON, heredoc,
// concatenation) splits the value into pieces.
func TestRedactHidesSecret(t *testing.T) {
	cases := []struct{ name, in string }{
		{"quote after colon, double", `http example.org Authorization:"Basic S3cr3t"`},
		{"quote after colon, single", `http example.org Authorization:'Token S3cr3t'`},
		{"json header", `curl -d '{"Authorization": "Basic S3cr3t"}' https://x`},
		{"escaped json header", `curl -d "{\"Authorization\": \"Basic S3cr3t\"}" https://x`},
		{"escaped quotes around value", `curl -H "Authorization: Basic \"S3cr3t\"" https://x`},
		{"scheme outside the list", `curl -H "X-Authorization: ApiKey S3cr3t" https://x`},
		{"aws signature", `curl -H "Proxy-Authorization: AWS4-HMAC-SHA256 Credential=a, Signature=S3cr3t" https://x`},
		{"digest response", `curl -H "X-Authorization: Digest username=\"a\", response=\"S3cr3t\"" https://x`},
		{"escaped spaces", `curl -H Authorization:\ ApiKey\ S3cr3t https://x`},
		{"unquoted header, quoted bearer", `curl -H Authorization: Bearer "S3cr3t" https://x`},
		{"unquoted header, quoted basic", `curl -H Authorization: Basic 'S3cr3t' https://x`},
		{"token=\"S\"", `curl -H Authorization: Token token="S3cr3t" https://x`},
		{"shell concatenation", `curl -H "Authorization: Bearer "S3cr3t https://x`},
		{"token on the next line", "curl -H 'Authorization: Basic\nS3cr3t' https://x"},
		{"python concatenation", `h = {"Authorization": 'Basic ' + 'S3cr3t'}`},
		{"quoted long bearer", `curl -H 'Authorization: Bearer "S3cr3tS3cr3t"' https://x`},
		{"bearer=", `echo bearer=S3cr3tS3cr3t`},
		{"bearer:", `echo bearer:S3cr3tS3cr3t`},
		{"bearer before key=value", `echo Bearer S3cr3tS3cr3t`},
		{"non-breaking space", "echo Bearer S3cr3tS3cr3t"},
		{"TOKEN=\"Bearer S\"", `export TOKEN="Bearer S3cr3tS3cr3t"`},
		{"quoted bearer", `echo Bearer "S3cr3tS3cr3t"`},
		{"Authorization=", `curl --header Authorization=Basic S3cr3t https://x`},
		{"Authorization= quoted", `export HDR="Authorization=Bearer S3cr3tS3cr3t"`},
		{"escaped crlf", "printf 'a\\r\\nAuthorization: Basic S3cr3t\\r\\n'"},
		{"heredoc", "cat <<EOF\nAuthorization: Basic S3cr3t\nEOF"},
		{"wget escaped", `wget --header=Authorization:\ Bearer\ S3cr3t https://x`},
		{"bearer in a custom header", `curl -H "X-Auth: Bearer S3cr3tS3cr3t" https://x`},
		{"bearer in a pipeline", `echo bearer S3cr3tS3cr3t | wc`},
		{"quoted authorization basic", `curl -H "Authorization: Basic S3cr3t" https://x`},
		{"backslash first in a value", `export PGPASSWORD=\!S3cr3tPass`},
		{"backslash inside a value", `export DB_PASSWORD=Hunter\!S3cr3t`},
		{"escaped dollar in a value", `mysql_pwd=abc\$S3cr3t`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); strings.Contains(got, "S3cr3t") {
				t.Errorf("Redact(%q) leaves the secret: %q", tc.in, got)
			}
		})
	}
}
