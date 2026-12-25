package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
	opnixerrors "github.com/brizzbuzz/opnix/internal/errors"
	"github.com/brizzbuzz/opnix/internal/onepass"
	"github.com/brizzbuzz/opnix/internal/secrets"
)

type fixtureProvider struct{ testClient }

func (fixtureProvider) ResolveSecret(ref string) (string, error) {
	if ref == "op://Example/Service/password" {
		return os.Getenv("VALUE"), nil
	}
	kind := opnixerrors.ProviderErrorMissingReference
	if ref == "op://Example/Service/limited" {
		kind = opnixerrors.ProviderErrorRateLimited
	}
	return "", &opnixerrors.ProviderResolutionError{Failures: []*opnixerrors.ProviderError{{
		Kind: kind, Reference: ref, Issue: "private provider detail",
	}}}
}

func (p fixtureProvider) ResolveSecrets(_ context.Context, refs []string) (map[string]string, error) {
	values := make(map[string]string)
	for _, ref := range refs {
		value, err := p.ResolveSecret(ref)
		if err != nil {
			return nil, err
		}
		values[ref] = value
	}
	return values, nil
}

// Run the real command parser and filesystem pipeline in a fresh process.
// Only the provider and systemctl are fakes; no production test switches.
func TestCLIProcess(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" || os.Getenv("OPNIX_TEST_CLI") != "1" {
		return
	}
	provider := func(path string) (fixtureProvider, error) {
		token, err := onepass.GetToken(path)
		if err != nil {
			return fixtureProvider{}, err
		}
		if token != "fixture-token" {
			return fixtureProvider{}, fmt.Errorf("unexpected token")
		}
		return fixtureProvider{}, nil
	}
	secret := newSecretCommand()
	secret.lockFile = "refresh.lock"
	secret.newClient = func(_ context.Context, path string) (secrets.SecretClient, error) { return provider(path) }
	env := newEnvCommand()
	env.newClient = func(path string) (secretResolver, error) { return provider(path) }
	os.Exit(run(os.Args[2:], []command{newTokenCommand(), env, secret}))
}

func invokeCLI(t *testing.T, dir, input string, env []string, code int, stdout, stderr string, args ...string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + dir, "HOME=" + dir, "OPNIX_TEST_CLI=1", "GORACE=atexit_sleep_ms=0"}, env...)
	cmd.Stdin = strings.NewReader(input)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || out.String() != stdout || diag.String() != stderr {
		t.Fatalf("%s: %v (want exit %d), stdout=%q stderr=%q", args[0], err, code, out.String(), diag.String())
	}
}

func writeFixture(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func installFixtureToken(t *testing.T, dir string) {
	t.Helper()
	invokeCLI(t, dir, "  fixture-token  \n", nil, 0, "",
		"Please paste your 1Password service account token (press Enter when done):\nToken successfully stored at token\n",
		"token", "set", "--path", "token")
	path := filepath.Join(dir, "token")
	if info, err := os.Lstat(path); err != nil || info.Mode() != 0600 {
		t.Fatal("token is not a private regular file")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "fixture-token" {
		t.Fatal("incorrect token contents")
	}
}

func TestCLIEnvironment(t *testing.T) {
	dir := t.TempDir()
	installFixtureToken(t, dir)
	writeFixture(t, dir, "env.json", `{"vars":[
		{"name":"Z","value":"static"},
		{"name":"KEY","reference":"op://Example/Service/password"},
		{"name":"OPTIONAL","reference":"op://Example/Service/missing","optional":true}
	]}`)
	for _, tc := range []struct{ format, want string }{
		{"shell", "export KEY='a'\"'\"'b $x'\nexport Z='static'\n"},
		{"dotenv", "KEY=\"a'b $x\"\nZ=static\n"},
		{"json", "{\n  \"KEY\": \"a'b $x\",\n  \"Z\": \"static\"\n}\n"},
	} {
		invokeCLI(t, dir, "", []string{"VALUE= a'b $x "}, 0, tc.want, "WARNING: optional environment variables skipped=1\n",
			"env", "--config", "env.json", "--token-file", "token", "--format", tc.format)
	}
	invokeCLI(t, dir, "", nil, 65, "", "ERROR: environment resolution failed\n",
		"env", "--token-file", "token", "--config-json", `{"vars":[{"name":"PRIVATE","reference":"op://Example/Service/missing"}]}`)
}

func TestCLIRotation(t *testing.T) {
	dir := t.TempDir()
	installFixtureToken(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(`#!/bin/sh
set -eu
printf '%s\0' "$#" "$@" >> argv
case "$1" in
  show)
    if [ "$STATE" = failed ]; then echo ActiveState=failed; else echo ActiveState=active; fi ;;
  --no-block)
    if [ "$STATE" = reject ]; then
      echo "private service detail" >&2
      exit 1
    fi ;;
  *) exit 2 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{
		"secrets":[
			{"name":"password","path":"field","reference":"op://Example/Service/password","services":["app"]},
			{"path":"archive","reference":"op://Example/Service/archive.bin","kind":"file","mode":"0640"}
		],
		"templates":[{"name":"app","path":"config","content":"key=%s","services":["app"]}],
		"systemdIntegration":{"enable":true,"restartOnChange":true,"changeDetection":{"enable":true,"hashFile":"state.json"}}
	}`, config.Placeholder("password"))
	writeFixture(t, dir, "config.json", cfg)
	for _, name := range []string{"missing", "limited"} {
		writeFixture(t, dir, name+".json", strings.Replace(cfg, "Service/password", "Service/"+name, 1))
	}
	const (
		probe       = "5\x00show\x00app\x00--property=ActiveState\x00--property=SubState\x00--property=Result\x00"
		restart     = probe + "3\x00--no-block\x00try-restart\x00app\x00"
		recoverUnit = probe + "3\x00--no-block\x00start\x00app\x00"
		complete    = "INFO: refresh=complete requested=3 published=3 "
		clean       = " observation_errors=0 status_errors=0 dispatch_errors=0 save_errors=0\n"
		accepted    = complete + "accepted=1 pending=0 recovery=0" + clean
		unchanged   = complete + "accepted=0 pending=0 recovery=0" + clean
	)
	for _, tc := range []struct {
		name, config, value, state  string
		code                        int
		diagnostic, argv, published string
	}{
		{"initial", "config.json", "old", "active", 0, accepted, restart, "old"},
		{"missing", "missing.json", "new", "active", 65, "ERROR: refresh=failed failure=reference requested=3 published=0 accepted=0 pending=0 recovery=0" + clean, "", "old"},
		{"rate limit", "limited.json", "new", "active", 75, "ERROR: refresh=failed failure=rate_limit requested=3 published=0 accepted=0 pending=0 recovery=0" + clean, "", "old"},
		{"rejected", "config.json", "new", "reject", 1, "ERROR: refresh=failed failure=systemd requested=3 published=3 accepted=0 pending=1 recovery=0 observation_errors=0 status_errors=0 dispatch_errors=1 save_errors=0\n", restart, "new"},
		{"retry", "config.json", "new", "active", 0, accepted, restart, "new"},
		{"settled", "config.json", "new", "active", 0, unchanged, probe, "new"},
		{"recovery", "config.json", "new", "failed", 0, complete + "accepted=1 pending=0 recovery=1" + clean, recoverUnit, "new"},
		{"healthy", "config.json", "new", "active", 0, unchanged, probe, "new"},
	} {
		t.Log(tc.name)
		writeFixture(t, dir, "argv", "")
		invokeCLI(t, dir, "", []string{"VALUE=" + tc.value, "STATE=" + tc.state}, tc.code, "", tc.diagnostic,
			"secret", "--config", tc.config, "--output", "outputs", "--token-file", "token")
		if got, err := os.ReadFile(filepath.Join(dir, "argv")); err != nil || string(got) != tc.argv {
			t.Fatalf("unexpected systemctl arguments: %q, %v", got, err)
		}
		assertPublishedTree(t, filepath.Join(dir, "outputs"), tc.published)
	}
}

func assertPublishedTree(t *testing.T, dir, value string) {
	t.Helper()
	want := map[string]struct {
		content string
		mode    os.FileMode
	}{
		"field":   {value, 0600},
		"config":  {"key=" + value, 0600},
		"archive": {"\x00\xff", 0640},
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("unexpected output tree %v: %v", entries, err)
	}
	for _, entry := range entries {
		expected, ok := want[entry.Name()]
		info, err := entry.Info()
		if !ok || err != nil || info.Mode() != expected.mode {
			t.Fatalf("unexpected entry or permissions: %s", entry.Name())
		}
		if data, err := os.ReadFile(filepath.Join(dir, entry.Name())); err != nil || string(data) != expected.content {
			t.Fatalf("incorrect contents: %s", entry.Name())
		}
	}
}
