package main

import (
	"errors"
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

type testClient struct{ err, fileErr error }

func (c testClient) ResolveSecrets([]string) (map[string]string, error) {
	return map[string]string{"op://Example/Service/password": "value"}, c.err
}
func (c testClient) ResolveFiles([]string) (map[string][]byte, error) { return nil, c.fileErr }

type testProcessor struct{ result *secrets.ProcessResult }

func (p testProcessor) Process(*config.Config) (*secrets.ProcessResult, error) { return p.result, nil }

type testSystemd struct{ outputs []systemd.Output }

func (m *testSystemd) ProcessOutputChanges(outputs []systemd.Output) error {
	m.outputs = outputs
	return nil
}

func TestSecretRunPassesProcessedOutputs(t *testing.T) {
	dir := t.TempDir()
	s := newSecretCommand()
	s.configFile = filepath.Join(dir, "config")
	if err := os.WriteFile(s.configFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	s.tokenFile = filepath.Join(dir, "token")
	services := []interface{}{"service"}
	cfg := &config.Config{Secrets: []config.Secret{{Path: "relative", Services: services}, {Services: services}}, Templates: []config.Template{{Name: "app"}}, SystemdIntegration: config.SystemdIntegration{Enable: true}}
	s.loadConfig = func(string) (*config.Config, error) { return cfg, nil }
	s.newClient = func(string) (secrets.SecretClient, error) { return testClient{}, nil }
	s.processorFactory = func(secrets.SecretClient, string) secretProcessor {
		return testProcessor{&secrets.ProcessResult{SecretPaths: map[string]string{"secret[0]:relative": "/actual/secret", "secret[1]:": "/actual/generated"}, ProcessedCount: 2, Templates: []secrets.TemplateResult{{Name: "app", Path: "/actual/template", Services: services}}}}
	}
	manager := &testSystemd{}
	s.systemdFactory = func(config.SystemdIntegration) (systemdManager, error) { return manager, nil }
	if err := s.Run(); err != nil {
		t.Fatal(err)
	}
	want := []systemd.Output{{Name: "secret[0]:relative", Path: "/actual/secret", Services: services}, {Name: "secret[1]:", Path: "/actual/generated", Services: services}, {Name: "template:app", Path: "/actual/template", Services: services}}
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
					if mode == "template" {
						want := "ERROR: failed to resolve template sources"
						if source == "file" {
							want = "ERROR: failed to resolve secret sources"
						}
						if diagnostic != want {
							t.Error("expected only the sanitized resolution error")
						}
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
	s := newSecretCommand()
	s.configFile, s.tokenFile, s.outputDir = filepath.Join(dir, "config"), filepath.Join(dir, "token"), dir
	s.loadConfig = func(string) (*config.Config, error) { return cfg, nil }
	s.newClient = func(string) (secrets.SecretClient, error) { return client, nil }

	stderr, err := os.CreateTemp(dir, "stderr")
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = stderr
	defer func() { os.Stderr = original }()
	code := run([]string{"opnix", "secret"}, []command{s})
	if err := stderr.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"field", "file", "app"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "old" {
			t.Errorf("%s changed after failed resolution", name)
		}
	}
	return code, strings.TrimSpace(string(output))
}

func TestSecretRunFailureDoesNotMutateOutput(t *testing.T) {
	for _, failure := range []string{"render", "provider"} {
		for _, existing := range []bool{false, true} {
			t.Run(failure+map[bool]string{false: "-missing", true: "-existing"}[existing], func(t *testing.T) {
				dir := t.TempDir()
				s := newSecretCommand()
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
				s.newClient = func(string) (secrets.SecretClient, error) { return client, nil }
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
