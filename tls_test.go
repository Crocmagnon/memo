package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestServesTLSWithGeneratedCert(t *testing.T) {
	cert, err := selfSignedCert([]string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.TLS == nil {
		t.Error("connexion non chiffrée")
	}
}

func TestCertIsReused(t *testing.T) {
	dir := t.TempDir()
	c1, err := loadOrCreateCert(dir, []string{"localhost"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := loadOrCreateCert(dir, []string{"localhost"})
	if err != nil || string(c1.Certificate[0]) != string(c2.Certificate[0]) {
		t.Errorf("certificat régénéré (err=%v)", err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "tls.key")); fi.Mode().Perm() != 0o600 {
		t.Errorf("clé en %o", fi.Mode().Perm())
	}
}
