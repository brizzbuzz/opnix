package systemd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestStartOnChange(t *testing.T) {
	const start = "--no-block start app\n"
	const restart = "--no-block try-restart app\n"
	for _, tc := range []struct {
		name, state, result string
		options             map[string]any
		changed, unchanged  string
	}{
		{"stopped by default", "inactive", "success", nil, restart, ""},
		{"explicitly disabled", "inactive", "success", map[string]any{"startOnChange": false}, restart, ""},
		{"completed oneshot", "inactive", "success", map[string]any{"startOnChange": true}, start, ""},
		{"active", "active", "success", map[string]any{"startOnChange": true}, restart, ""},
		{"active reload", "active", "success", map[string]any{"startOnChange": true, "restart": false}, "--no-block reload app\n", ""},
		{"active signal", "active", "success", map[string]any{"startOnChange": true, "signal": "SIGHUP"}, "kill\n--kill-whom=main\n--signal=SIGHUP\n--\napp\n", ""},
		{"failed", "failed", "exit-code", map[string]any{"startOnChange": true}, start, start},
		{"blocked", "inactive", "dependency", map[string]any{"startOnChange": true}, start, start},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("FAKE_FAILURE", "")
			checkpointFile(t, dir, "app.status", "ActiveState="+tc.state+"\nResult="+tc.result+"\n")
			output := Output{Name: "template:app", Path: checkpointFile(t, dir, "rendered", "first"), Services: []string{"app"}}
			if tc.options != nil {
				output.Services = map[string]any{"app": tc.options}
			}
			for _, want := range []string{tc.changed, tc.unchanged} {
				m := checkpointManager(t, dir, false)
				if err := m.ProcessOutputChanges([]Output{output}); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(dir, "actions"))
				if err != nil || string(got) != want {
					t.Fatalf("got %q, %v; want %q", got, err, want)
				}
			}
		})
	}
}

func TestRejectedStartRetries(t *testing.T) {
	dir := t.TempDir()
	checkpointFile(t, dir, "app.status", "ActiveState=inactive\nResult=success\n")
	services := map[string]any{"app": map[string]any{"startOnChange": true}}
	outputs := []Output{
		{Name: "field", Path: checkpointFile(t, dir, "field", "first"), Services: services},
		{Name: "template:app", Path: checkpointFile(t, dir, "rendered", "first"), Services: services},
	}
	const start = "--no-block start app\n"
	for _, step := range []struct{ content, reject, want string }{
		{"first", "", start},
		{"second", "app", start},
		{"second", "", start},
		{"second", "", ""},
	} {
		checkpointFile(t, dir, "field", step.content)
		m := checkpointManager(t, dir, false)
		t.Setenv("FAKE_REJECT_UNIT", step.reject)
		if err := m.ProcessOutputChanges(outputs); (err != nil) != (step.reject != "") {
			t.Fatalf("unexpected dispatch result: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "actions"))
		if err != nil || string(got) != step.want {
			t.Fatalf("got %q, %v; want %q", got, err, step.want)
		}
	}
}

func TestTemplateOutputChangesAndRecovery(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "systemctl.log")
	t.Setenv("FAKE_SYSTEMCTL_DIR", dir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", logFile)
	statusPath := filepath.Join(dir, "app.status")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(statusPath, "ActiveState=active\nSubState=running\nResult=success\n")
	path := filepath.Join(dir, "rendered")
	write(path, "first")
	store, err := NewHashStore(filepath.Join(dir, "hashes.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{config: config.SystemdIntegration{Enable: true, RestartOnChange: true, ChangeDetection: config.ChangeDetection{Enable: true}, ErrorHandling: config.ErrorHandling{MaxRetries: 1}}, hashStore: store, systemctl: writeFakeSystemctl(t, dir)}
	outputs := []Output{{Name: "template:app", Path: path, Services: []interface{}{"app"}}}
	for _, step := range []struct{ content, status, want string }{
		{"first", "", "--no-block try-restart app\n"},
		{"first", "", ""},
		{"second", "", "--no-block try-restart app\n"},
		{"second", "ActiveState=inactive\nSubState=dead\nResult=dependency\n", "--no-block start app\n"},
	} {
		write(path, step.content)
		if step.status != "" {
			write(statusPath, step.status)
		}
		write(logFile, "")
		if err := m.ProcessOutputChanges(outputs); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(logFile)
		if err != nil || string(got) != step.want {
			t.Fatalf("content %q: actions %q, want %q: %v", step.content, got, step.want, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "hashes.json"))
	if err != nil || !strings.Contains(string(data), path) {
		t.Fatalf("missing persisted template hash: %s, %v", data, err)
	}
}
