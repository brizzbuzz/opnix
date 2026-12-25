package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
	opnixerrors "github.com/brizzbuzz/opnix/internal/errors"
	"github.com/brizzbuzz/opnix/internal/secrets"
	"github.com/brizzbuzz/opnix/internal/systemd"
)

type statusManager struct {
	outcome systemd.Outcome
	err     error
}

func (m *statusManager) ApplyOutputChanges([]systemd.Output) (systemd.Outcome, error) {
	return m.outcome, m.err
}

func TestStatusOnlyReadsSnapshot(t *testing.T) {
	dir := t.TempDir()
	scope := filepath.Join(dir, "scope")
	if err := os.Mkdir(scope, 0700); err != nil {
		t.Fatal(err)
	}
	// A private read-only scope contains no token, configuration or change state.
	record := filepath.Join(scope, "refresh.json")
	if err := os.WriteFile(record, []byte(`{"version":1,"lastAttempt":"2026-01-01T12:00:00Z","lastSuccess":"2026-01-01T12:00:00Z","outcome":"complete","pending":0}`), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(scope, 0500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(scope, 0700) }()
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "")
	t.Setenv("PATH", dir)
	for _, name := range []string{"systemctl", "op"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho called > \"$MARKER\"\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MARKER", filepath.Join(dir, "called"))
	command := newStatusCommand()
	code, out, diag := captureCommand(t, command, "--status-dir", scope)
	if code != 0 || diag != "" || !strings.Contains(out, "Stale: unknown") {
		t.Fatal("unexpected status without threshold")
	}
	if _, err := os.Stat(os.Getenv("MARKER")); !os.IsNotExist(err) {
		t.Fatal("status invoked an external command")
	}
	if files, err := os.ReadDir(scope); err != nil || len(files) != 1 {
		t.Fatal("status wrote additional files")
	}
	if info, err := os.Stat(record); err != nil || info.Mode().Perm() != 0400 {
		t.Fatal("status repaired permissions")
	}
}

func TestLocalStatus(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "private-scope")
	path := filepath.Join(dir, "refresh.json")
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	manager := &statusManager{}
	var clientErr error
	refresh := func(want int) {
		t.Helper()
		s := testSecretCommand(t)
		s.now = clock
		s.loadConfig = func(string) (*config.Config, error) {
			return &config.Config{
				Secrets:            []config.Secret{{Path: "private-field", Reference: "op://Example/Service/password"}},
				SystemdIntegration: config.SystemdIntegration{Enable: true},
			}, nil
		}
		s.newClient = func(context.Context, string) (secrets.SecretClient, error) { return testClient{}, clientErr }
		s.systemdFactory = func(config.SystemdIntegration) (systemdManager, error) { return manager, nil }
		code, _, diag := captureCommand(t, s, "--output", base, "--status-dir", dir)
		if code != want || strings.Contains(diag, "status not recorded") {
			t.Fatalf("refresh exit %d: %s", code, diag)
		}
	}
	check := func(format, want string) {
		t.Helper()
		c := newStatusCommand()
		c.now = clock
		code, out, diag := captureCommand(t, c, "--status-dir", dir, "--format", format, "--max-age", "1h")
		if code != 0 || diag != "" || out != want+"\n" {
			t.Fatalf("status exit %d: %q %q; want %q", code, out, diag, want)
		}
	}
	check("json", `{"version":1,"lastAttempt":null,"lastSuccess":null,"outcome":"never","pending":null,"stale":null}`)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("status created a scope")
	}
	refresh(0)
	check("human", "Last attempt: 2026-01-01T12:00:00Z\nLast success: 2026-01-01T12:00:00Z\nOutcome: complete\nPending actions: 0\nStale: false")

	now = now.Add(2 * time.Hour)
	manager.outcome = systemd.Outcome{Pending: 2, DispatchErrors: 1}
	refresh(0)
	check("json", `{"version":1,"lastAttempt":"2026-01-01T14:00:00Z","lastSuccess":"2026-01-01T12:00:00Z","outcome":"partial","pending":2,"stale":true}`)
	manager.err = errors.New("private service failure")
	refresh(1)
	check("human", "Last attempt: 2026-01-01T14:00:00Z\nLast success: 2026-01-01T12:00:00Z\nOutcome: failed\nPending actions: 2\nStale: true")

	clientErr = opnixerrors.TokenError("private token", "private path", os.ErrNotExist)
	refresh(1)
	check("json", `{"version":1,"lastAttempt":"2026-01-01T14:00:00Z","lastSuccess":"2026-01-01T12:00:00Z","outcome":"skipped","pending":null,"stale":true}`)
	clientErr = &opnixerrors.ProviderError{Kind: opnixerrors.ProviderErrorRateLimited, Issue: "private error"}
	refresh(75)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	check("json", `{"version":1,"lastAttempt":"2026-01-01T14:00:00Z","lastSuccess":"2026-01-01T12:00:00Z","outcome":"failed","pending":null,"stale":true}`)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("status modified snapshot")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != `{"version":1,"lastAttempt":"2026-01-01T14:00:00Z","lastSuccess":"2026-01-01T12:00:00Z","outcome":"failed","pending":null}`+"\n" {
		t.Fatal("unexpected private record")
	}

	if err := os.WriteFile(path, []byte("private-corruption"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, diag := captureCommand(t, newStatusCommand(), "--status-dir", dir, "--format", "json")
	if code != 1 || out != "" || strings.Contains(diag, "private-") {
		t.Fatal("unsafe corrupt status diagnostic")
	}
	s := testSecretCommand(t)
	s.loadConfig = func(string) (*config.Config, error) { return nil, errors.New("private-config") }
	code, _, diag = captureCommand(t, s, "--status-dir", dir)
	if code != 1 || !strings.Contains(diag, "status not recorded") || strings.Contains(diag, "private-") {
		t.Fatal("missing sanitized recording warning")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "private-corruption" {
		t.Fatal("corrupt history replaced")
	}
}
