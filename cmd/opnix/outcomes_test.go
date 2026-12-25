package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/secrets"
)

func TestRefreshOutcomes(t *testing.T) {
	const success = "INFO: refresh=complete requested=2 published=2 accepted=3 pending=0 recovery=1 observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0"
	const retry = "WARNING: retrying service action (attempt 2/2)\n"
	for _, tc := range []struct {
		name      string
		keepGoing bool
		code      int
		want      string
	}{
		{"success", false, 0, success},
		{"config", false, 1, "ERROR: refresh=failed failure=configuration; check configuration access and declarations"},
		{"retry", false, 0, retry + success},
		{"reject", true, 0, "WARNING: refresh=partial requested=2 published=2 accepted=2 pending=1 recovery=1 observation_errors=0 status_errors=0 dispatch_errors=1 save_errors=0"},
		{"reject", false, 1, "ERROR: refresh=failed failure=systemd requested=2 published=2 accepted=1 pending=2 recovery=1 observation_errors=0 status_errors=0 dispatch_errors=1 save_errors=0"},
		{"status", true, 0, "WARNING: refresh=partial requested=2 published=2 accepted=2 pending=1 recovery=1 observation_errors=0 status_errors=1 dispatch_errors=0 save_errors=0"},
		{"corrupt", false, 1, "ERROR: refresh=failed failure=invalid_change_state requested=2 published=2 accepted=0 pending=0 recovery=0 observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0"},
		{"publication", false, 1, "ERROR: refresh=failed failure=publication requested=2 published=1 accepted=0 pending=0 recovery=0 observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0"},
		{"client", false, 1, "ERROR: refresh=failed failure=client requested=2 published=0 accepted=0 pending=0 recovery=0 observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("SCENARIO", tc.name)
			t.Setenv("ATTEMPT", filepath.Join(dir, "attempt"))
			write := func(name, content string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write("systemctl", `#!/bin/sh
if [ "$1" = show ]; then
  case "$2" in
    a-private) echo ActiveState=failed; exit 0 ;;
    b-private) if [ "$SCENARIO" = status ]; then echo raw-status >&2; exit 1; fi ;;
  esac
  echo ActiveState=active
  exit 0
fi
echo "raw-error private-hash $3" >&2
if [ "$3" = b-private ]; then
  case "$SCENARIO" in
    reject) exit 1 ;;
    retry) if [ ! -f "$ATTEMPT" ]; then : > "$ATTEMPT"; exit 1; fi ;;
  esac
fi
exit 0
`)
			if tc.name == "corrupt" {
				write("state", `{"hashes":{"private-path":{"hash":"private-hash"}}}`)
			}
			units := []string{"c-private", "b-private", "a-private"}
			cfg := &config.Config{
				Secrets:   []config.Secret{{Path: "private-field", Reference: "op://Example/Service/password", Services: units}},
				Templates: []config.Template{{Name: "private-template", Path: "private-rendered", Content: "private-value", Services: units}},
				SystemdIntegration: config.SystemdIntegration{Enable: true, RestartOnChange: true,
					ChangeDetection: config.ChangeDetection{Enable: true, HashFile: filepath.Join(dir, "state")},
					ErrorHandling:   config.ErrorHandling{ContinueOnError: tc.keepGoing, MaxRetries: 1}},
			}
			if tc.name == "retry" {
				cfg.SystemdIntegration.ErrorHandling.MaxRetries = 2
			}
			s := testSecretCommand(t)
			s.outputDir = dir
			s.loadConfig = func(string) (*config.Config, error) {
				if tc.name == "config" {
					return nil, errors.New("private-path private-reference")
				}
				return cfg, nil
			}
			s.newClient = func(context.Context, string) (secrets.SecretClient, error) {
				if tc.name == "client" {
					return nil, errors.New("raw private-token")
				}
				if tc.name == "publication" {
					// Block the template after preflight, even when running as root.
					return testClient{onResolve: func() {
						if err := os.Mkdir(filepath.Join(dir, "private-rendered"), 0700); err != nil {
							t.Fatal(err)
						}
					}}, nil
				}
				return testClient{}, nil
			}
			if code, got := runSecretDiagnostic(t, s); code != tc.code || got != tc.want {
				t.Fatalf("exit %d, stderr %q; want %d, %q", code, got, tc.code, tc.want)
			}
		})
	}
}

type failingResolver struct{}

func (failingResolver) ResolveSecret(string) (string, error) {
	return "", errors.New("raw provider error")
}

func TestEnvSummaryPreservesJSON(t *testing.T) {
	e := newEnvCommand()
	e.configJSON = `{"format":"json","vars":[{"name":"SAFE","value":"expected"},{"name":"PRIVATE","reference":"op://Example/Service/password","optional":true}]}`
	e.newClient = func(string) (secretResolver, error) { return failingResolver{}, nil }
	code, out, diagnostic := captureCommand(t, e)
	if code != 0 || out != "{\n  \"SAFE\": \"expected\"\n}\n" || diagnostic != "WARNING: optional environment variables skipped=1" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diagnostic)
	}
}
