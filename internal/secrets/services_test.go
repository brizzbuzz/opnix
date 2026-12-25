package secrets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestServiceValidationBeforePublication(t *testing.T) {
	const ref = "op://Example/Service/password"
	for _, tc := range []struct{ name, first, second string }{
		{"inconsistent start permission", `{"app":{"startOnChange":true}}`, `["app"]`},
		{"invalid start permission", `{"app":{"startOnChange":"true"}}`, "null"},
		{"invalid list entry", `["app",42]`, "null"},
		{"invalid option", `{"app":{"restart":"false"}}`, "null"},
		{"invalid dependency", `{"app":{"after":["network.target",null]}}`, "null"},
		{"different signals", `{"app":{"signal":"SIGHUP"}}`, `{"app":{"signal":"SIGUSR1"}}`},
		{"signal and restart", `{"app":{"signal":"SIGHUP"}}`, `["app"]`},
		{"signal and reload", `{"app":{"signal":"SIGHUP"}}`, `{"app":{"restart":false}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, pair := range [][2]string{{tc.first, tc.second}, {tc.second, tc.first}} {
				dir := t.TempDir()
				path := filepath.Join(dir, "field")
				if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
				cfg := &config.Config{
					Secrets:            []config.Secret{{Path: "field", Reference: ref}},
					Templates:          []config.Template{{Name: "app", Path: "rendered", Content: "fixture"}},
					SystemdIntegration: config.SystemdIntegration{Enable: true, RestartOnChange: true, ErrorHandling: config.ErrorHandling{ContinueOnError: true}},
				}
				if err := json.Unmarshal([]byte(pair[0]), &cfg.Secrets[0].Services); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(pair[1]), &cfg.Templates[0].Services); err != nil {
					t.Fatal(err)
				}
				client := &mockClient{secrets: map[string]string{ref: "new"}, resolveCalls: map[string]int{}}
				_, err := NewProcessor(client, dir).Process(cfg)
				if err == nil || !strings.Contains(err.Error(), "service") || len(client.resolveCalls) != 0 {
					t.Fatalf("expected service validation before retrieval: %v", err)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != "old" {
					t.Fatal("existing output changed")
				}
				if _, err := os.Lstat(filepath.Join(dir, "rendered")); !os.IsNotExist(err) {
					t.Fatal("template published")
				}
			}
		})
	}
}
