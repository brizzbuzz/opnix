package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
	opnixerrors "github.com/brizzbuzz/opnix/internal/errors"
	"github.com/brizzbuzz/opnix/internal/secrets"
	"github.com/brizzbuzz/opnix/internal/systemd"
)

type testClient struct {
	err, fileErr error
	onResolve    func()
}

func testSecretCommand(t *testing.T) *secretCommand {
	t.Helper()
	s := newSecretCommand()
	s.lockFile = filepath.Join(t.TempDir(), "refresh.lock")
	return s
}

func (c testClient) ResolveSecrets(context.Context, []string) (map[string]string, error) {
	if c.onResolve != nil {
		c.onResolve()
	}
	return map[string]string{"op://Example/Service/password": "value"}, c.err
}
func (c testClient) ResolveFiles(context.Context, []string) (map[string][]byte, error) {
	return map[string][]byte{"op://Example/Service/archive.bin": {0, 0xff}}, c.fileErr
}

type testSystemd struct{ outputs []systemd.Output }

func (m *testSystemd) ApplyOutputChanges(outputs []systemd.Output) (systemd.Outcome, error) {
	m.outputs = outputs
	return systemd.Outcome{}, nil
}

func TestSecretRunPassesProcessedOutputs(t *testing.T) {
	dir := t.TempDir()
	s := testSecretCommand(t)
	s.configFile = filepath.Join(dir, "config")
	if err := os.WriteFile(s.configFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.tokenFile = filepath.Join(dir, "token")
	services := []interface{}{"service"}
	s.outputDir = filepath.Join(dir, "output")
	cfg := &config.Config{
		PathTemplate: "{dir}/archive",
		Defaults:     map[string]string{"dir": "prepared"},
		Secrets: []config.Secret{
			{Name: "password", Reference: "op://Example/Service/password", Path: "{dir}/field", Mode: "0640", Services: services},
			{Kind: config.SecretKindFile, Reference: "op://Example/Service/archive.bin", Services: services},
		},
		Templates:          []config.Template{{Name: "app", Path: "app", Content: config.Placeholder("password"), Services: services}},
		SystemdIntegration: config.SystemdIntegration{Enable: true},
	}
	s.loadConfig = func(string) (*config.Config, error) { return cfg, nil }
	s.newClient = func(context.Context, string) (secrets.SecretClient, error) {
		return testClient{onResolve: func() {
			// Change inputs after preflight to detect a second resolution during publication.
			cfg.Defaults["dir"] = "changed"
			cfg.Secrets[0].Mode = "0600"
			cfg.Secrets[1].Owner = "opnix-missing-owner-1438"
			cfg.Templates[0].Path = "changed-app"
		}}, nil
	}
	manager := &testSystemd{}
	s.systemdFactory = func(config.SystemdIntegration) (systemdManager, error) { return manager, nil }
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	want := []systemd.Output{
		{Name: "secret[0]:{dir}/field", Path: filepath.Join(s.outputDir, "prepared/field"), Services: services},
		{Name: "secret[1]:", Path: filepath.Join(s.outputDir, "prepared/archive"), Services: services},
		{Name: "template:app", Path: filepath.Join(s.outputDir, "app"), Services: services},
	}
	for i, content := range []string{"value", "\x00\xff", "value"} {
		if got, err := os.ReadFile(want[i].Path); err != nil || string(got) != content {
			t.Fatalf("incorrect output %d: %v", i, err)
		}
	}
	if info, err := os.Stat(want[0].Path); err != nil || info.Mode().Perm() != 0640 {
		t.Fatal("field did not retain prepared mode")
	}
	if !reflect.DeepEqual(manager.outputs, want) {
		t.Fatalf("outputs = %#v, want %#v", manager.outputs, want)
	}
}

func TestSecretProviderExitCodes(t *testing.T) {
	for _, tc := range []struct {
		kind opnixerrors.ProviderErrorKind
		code int
	}{
		{opnixerrors.ProviderErrorMissingReference, 65},
		{opnixerrors.ProviderErrorRateLimited, 75},
		{opnixerrors.ProviderErrorTransient, 1},
	} {
		for _, source := range []string{"field", "file"} {
			for _, mode := range []string{"plain", "template"} {
				t.Run(string(tc.kind)+"/"+source+"/"+mode, func(t *testing.T) {
					code, diagnostic := runProviderFailure(t, tc.kind, source, mode == "template")
					if code != tc.code {
						t.Errorf("exit code = %d, want %d", code, tc.code)
					}
					count := 2
					if mode == "template" {
						count++
					}
					class := map[int]string{1: "processing", 65: "reference", 75: "rate_limit"}[tc.code]
					want := fmt.Sprintf("ERROR: refresh=failed failure=%s requested=%d published=0 accepted=0 pending=0 recovery=0 observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0", class, count)
					if diagnostic != want {
						t.Errorf("unexpected provider diagnostic: %q", diagnostic)
					}
				})
			}
		}
	}
}

func runProviderFailure(t *testing.T, kind opnixerrors.ProviderErrorKind, source string, withTemplate bool) (int, string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"config", "token", "field", "file", "app"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Secrets: []config.Secret{
		{Name: "password", Path: "field", Reference: "op://Example/Service/password"},
		{Kind: config.SecretKindFile, Path: "file", Reference: "op://Example/Service/archive.bin"},
	}}
	if withTemplate {
		cfg.Templates = []config.Template{{Name: "app", Path: "app", Content: config.Placeholder("password")}}
	}
	failure := &opnixerrors.ProviderError{Kind: kind, Issue: "private-detail"}
	resolutionErr := &opnixerrors.ProviderResolutionError{Failures: []*opnixerrors.ProviderError{failure}}
	client := testClient{}
	if source == "file" {
		failure.Reference = cfg.Secrets[1].Reference
		client.fileErr = resolutionErr
	} else {
		failure.Reference = cfg.Secrets[0].Reference
		client.err = resolutionErr
	}
	s := testSecretCommand(t)
	s.configFile, s.tokenFile, s.outputDir = filepath.Join(dir, "config"), filepath.Join(dir, "token"), dir
	s.loadConfig = func(string) (*config.Config, error) { return cfg, nil }
	s.newClient = func(context.Context, string) (secrets.SecretClient, error) { return client, nil }

	code, diagnostic := runSecretDiagnostic(t, s)
	for _, name := range []string{"field", "file", "app"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "old" {
			t.Errorf("%s changed after failed resolution", name)
		}
	}
	return code, diagnostic
}

func runSecretDiagnostic(t *testing.T, s *secretCommand) (int, string) {
	t.Helper()
	code, stdout, diagnostic := captureCommand(t, s)
	if stdout != "" {
		t.Error("unexpected secret command stdout")
	}
	return code, diagnostic
}

func captureCommand(t *testing.T, cmd command, args ...string) (int, string, string) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *os.File {
		t.Helper()
		f, err := os.CreateTemp(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	read := func(f *os.File) string {
		t.Helper()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	stderr, stdout := open("stderr"), open("stdout")
	oldErr, oldOut := os.Stderr, os.Stdout
	os.Stderr, os.Stdout = stderr, stdout
	defer func() { os.Stderr, os.Stdout = oldErr, oldOut }()
	code := run(append([]string{"opnix", cmd.Name()}, args...), []command{cmd})
	return code, read(stdout), strings.TrimSpace(read(stderr))
}

func TestSecretRunFailureDoesNotMutateOutput(t *testing.T) {
	for _, failure := range []string{"render", "provider"} {
		for _, existing := range []bool{false, true} {
			t.Run(failure+map[bool]string{false: "-missing", true: "-existing"}[existing], func(t *testing.T) {
				dir := t.TempDir()
				s := testSecretCommand(t)
				s.configFile = filepath.Join(dir, "config")
				if err := os.WriteFile(s.configFile, nil, 0600); err != nil {
					t.Fatal(err)
				}
				s.tokenFile = filepath.Join(dir, "token")
				s.outputDir = filepath.Join(dir, "output")
				probe := filepath.Join(s.outputDir, ".opnix-test")
				if existing {
					if err := os.Mkdir(s.outputDir, 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(probe, []byte("keep"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				cfg := &config.Config{Secrets: []config.Secret{{Name: "password", Path: "source", Reference: "op://Example/Service/password"}}, Templates: []config.Template{{Name: "app", Path: "app", Content: "<OPNIX:invalid>"}}}
				client := testClient{}
				if failure == "provider" {
					cfg.Templates[0].Content = config.Placeholder("password")
					client.err = errors.New("provider failed")
				}
				s.loadConfig = func(string) (*config.Config, error) { return cfg, nil }
				s.newClient = func(context.Context, string) (secrets.SecretClient, error) { return client, nil }
				if err := s.Run(); err == nil {
					t.Fatal("expected processing failure")
				}
				if existing {
					data, err := os.ReadFile(probe)
					if err != nil || string(data) != "keep" {
						t.Fatalf("probe changed: %q, %v", data, err)
					}
				} else if _, err := os.Stat(s.outputDir); !os.IsNotExist(err) {
					t.Fatalf("output directory exists or stat failed: %v", err)
				}
			})
		}
	}
}
