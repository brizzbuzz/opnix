package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/secrets"
	"github.com/brizzbuzz/opnix/internal/systemd"
)

type controlledClient struct {
	testClient
	value        string
	beforeReturn func(context.Context)
}

func (c controlledClient) ResolveSecrets(ctx context.Context, refs []string) (map[string]string, error) {
	if c.beforeReturn != nil {
		c.beforeReturn(ctx)
	}
	return map[string]string{refs[0]: c.value}, nil
}

func refreshFixture(t *testing.T, dir string, client controlledClient) *secretCommand {
	t.Helper()
	s := testSecretCommand(t)
	s.outputDir = dir
	s.lockFile = filepath.Join(dir, "refresh.lock")
	s.loadConfig = func(string) (*config.Config, error) {
		const ref = "op://Example/Service/password"
		return &config.Config{Secrets: []config.Secret{{Reference: ref, Path: "shared"}, {Reference: ref, Path: client.value}}}, nil
	}
	s.newClient = func(context.Context, string) (secrets.SecretClient, error) { return client, nil }
	return s
}

func TestOverlappingRefreshes(t *testing.T) {
	dir := t.TempDir()
	// The real manager checkpoints files with no unit actions. Never look up
	// host systemctl, and fail if the fixture accidentally requests a unit.
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "changes.json")
	synctest.Test(t, func(t *testing.T) {
		providerGate, checkpointGate := make(chan struct{}), make(chan struct{})
		first := refreshFixture(t, dir, controlledClient{value: "older", beforeReturn: func(context.Context) { <-providerGate }})
		second := refreshFixture(t, dir, controlledClient{value: "newer"})
		for _, s := range []*secretCommand{first, second} {
			load := s.loadConfig
			s.loadConfig = func(path string) (*config.Config, error) {
				cfg, err := load(path)
				cfg.SystemdIntegration = config.SystemdIntegration{Enable: true, ChangeDetection: config.ChangeDetection{Enable: true, HashFile: state}}
				return cfg, err
			}
		}
		first.systemdFactory = func(cfg config.SystemdIntegration) (systemdManager, error) {
			manager, err := systemd.NewManager(cfg)
			<-checkpointGate
			return manager, err
		}
		secondStarted := make(chan struct{})
		second.newClient = func(ctx context.Context, _ string) (secrets.SecretClient, error) {
			close(secondStarted)
			deadline, _ := ctx.Deadline()
			if time.Until(deadline) != 5*time.Minute {
				t.Error("lock wait consumed provider deadline")
			}
			return controlledClient{value: "newer"}, nil
		}
		done := make(chan error, 2)
		go func() { done <- first.Run() }()
		synctest.Wait()
		go func() { done <- second.Run() }()
		synctest.Wait()
		select {
		case <-secondStarted:
			t.Error("overlap during provider retrieval")
		default:
		}
		close(providerGate)
		synctest.Wait()
		<-time.After(time.Second)
		synctest.Wait()
		select {
		case <-secondStarted:
			t.Error("overlap before checkpoint save")
		default:
		}
		close(checkpointGate)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
	})
	if got, err := os.ReadFile(filepath.Join(dir, "shared")); err != nil || string(got) != "newer" {
		t.Fatal("older value overwrote newer refresh")
	}
	store, err := systemd.NewHashStore(state)
	if err != nil || len(store.Hashes) != 3 {
		t.Fatal("checkpoint state lost or corrupted")
	}
	for _, name := range []string{"older", "newer", "shared"} {
		entry := store.Hashes[filepath.Join(dir, name)]
		if entry.Hash == "" || entry.Pending {
			t.Fatalf("missing acknowledgement for %s", name)
		}
	}
	if store.Hashes[filepath.Join(dir, "shared")].Hash != store.Hashes[filepath.Join(dir, "newer")].Hash {
		t.Fatal("outdated checkpoint")
	}
}

func TestUnsafeRefreshLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if lock, err := acquireRefreshLock(t.Context(), path); err == nil {
		_ = lock.Close()
		t.Fatal("followed a symlink lock")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "untouched" {
		t.Fatal("lock modified target")
	}
}

func TestRefreshLockTimeout(t *testing.T) {
	dir := t.TempDir()
	s := refreshFixture(t, dir, controlledClient{value: "blocked"})
	lock, err := acquireRefreshLock(t.Context(), s.lockFile)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	s.loadConfig = func(string) (*config.Config, error) { t.Fatal("contending command ran"); return nil, nil }
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		code, diag := runSecretDiagnostic(t, s)
		if code != 1 || !strings.Contains(diag, "failure=lock_timeout") || time.Since(start) != 30*time.Second {
			t.Fatalf("unexpected contention: %d %s", code, diag)
		}
	})
}

func TestProviderDeadline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shared")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		s := refreshFixture(t, dir, controlledClient{value: "late", beforeReturn: func(ctx context.Context) { <-ctx.Done() }})
		start := time.Now()
		code, _, diag := captureCommand(t, s, "--timeout", "2s")
		if code != 1 || !strings.Contains(diag, "failure=timeout") || time.Since(start) != 2*time.Second {
			t.Fatalf("unexpected timeout: %d %s", code, diag)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != "keep" {
			t.Fatal("published late result")
		}
		if _, err := os.Stat(filepath.Join(dir, "late")); !os.IsNotExist(err) {
			t.Fatal("created missing output")
		}
		next := refreshFixture(t, dir, controlledClient{value: "retry", beforeReturn: func(ctx context.Context) {
			if _, ok := ctx.Deadline(); ok {
				t.Error("deadline not disabled")
			}
		}})
		if code, _, diag := captureCommand(t, next, "--timeout", "0"); code != 0 {
			t.Fatalf("lock not released: %s", diag)
		}
	})
}
