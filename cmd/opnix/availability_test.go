package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brizzbuzz/opnix/internal/onepass"
	"github.com/brizzbuzz/opnix/internal/secrets"
)

func TestTokenAvailability(t *testing.T) {
	for _, tc := range []struct{ name, reason string }{
		{"absent", "missing"},
		{"empty", "empty"},
		{"whitespace", "empty"},
		{"unreadable", "unreadable"},
		{"override", ""},
		{"override-empty-file", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "")
			dir := t.TempDir()
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("config", `{
				"defaults":{"name":"private-field"},
				"secrets":[{"path":"{name}","reference":"op://Example/Service/password"}],
				"templates":[{"name":"app","path":"private-template","content":"fixture"}]
			}`)
			write("private-field", "old-value")
			s := testSecretCommand(t)
			s.configFile = filepath.Join(dir, "config")
			s.outputDir = dir
			s.tokenFile = filepath.Join(dir, "private-token")
			switch tc.name {
			case "empty":
				write("private-token", "")
			case "whitespace":
				write("private-token", " \n")
			case "unreadable":
				// Reading a directory fails even when running as root.
				if err := os.Mkdir(s.tokenFile, 0700); err != nil {
					t.Fatal(err)
				}
			case "override-empty-file":
				write("private-token", "")
				fallthrough
			case "override":
				t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "synthetic-override")
			}
			s.newClient = func(_ context.Context, path string) (secrets.SecretClient, error) {
				token, err := onepass.GetToken(path)
				if err != nil {
					return nil, err
				}
				if token != "synthetic-override" {
					t.Fatal("unexpected token source")
				}
				return testClient{}, nil
			}
			code, diagnostic := runSecretDiagnostic(t, s)
			if tc.reason == "" {
				if code != 0 || !strings.HasPrefix(diagnostic, "INFO: refresh=complete requested=2 published=2 ") {
					t.Fatal("environment override should succeed without token warnings")
				}
				if got, err := os.ReadFile(filepath.Join(dir, "private-field")); err != nil || string(got) != "value" {
					t.Fatal("override did not refresh output")
				}
				return
			}
			want := "ERROR: refresh skipped: token file " + tc.reason + "; outputs: present=1 missing=1 unknown=0 (contents and freshness not verified)"
			if code != 1 || diagnostic != want {
				t.Errorf("exit=%d, diagnostic mismatch: %s", code, strings.ReplaceAll(diagnostic, dir, "<temp>"))
			}
			if got, err := os.ReadFile(filepath.Join(dir, "private-field")); err != nil || string(got) != "old-value" {
				t.Fatal("existing output changed")
			}
			if _, err := os.Stat(filepath.Join(dir, "private-template")); !os.IsNotExist(err) {
				t.Fatal("missing output created")
			}
		})
	}
}
