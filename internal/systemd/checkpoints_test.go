package systemd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func checkpointManager(t *testing.T, dir string, keepGoing bool) *Manager {
	t.Helper()
	log := filepath.Join(dir, "actions")
	t.Setenv("FAKE_SYSTEMCTL_DIR", dir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", log)
	t.Setenv("FAKE_REJECT_UNIT", "")
	if err := os.WriteFile(log, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewHashStore(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Manager{
		config: config.SystemdIntegration{
			Enable:          true,
			RestartOnChange: true,
			ChangeDetection: config.ChangeDetection{Enable: true},
			ErrorHandling:   config.ErrorHandling{ContinueOnError: keepGoing, MaxRetries: 1},
		},
		systemctl: writeFakeSystemctl(t, dir),
		hashStore: store,
	}
}

func checkpointFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDispatchCheckpoints(t *testing.T) {
	for _, failure := range []string{"dispatch", "status"} {
		for _, keepGoing := range []bool{false, true} {
			policy := "strict"
			if keepGoing {
				policy = "continue"
			}
			t.Run(failure+"/"+policy, func(t *testing.T) {
				dir := t.TempDir()
				m := checkpointManager(t, dir, keepGoing)
				checkpointFile(t, dir, "a.status", "ActiveState=active\n")
				checkpointFile(t, dir, "c.status", "ActiveState=active\n")
				if failure == "dispatch" {
					checkpointFile(t, dir, "b.status", "ActiveState=active\n")
					t.Setenv("FAKE_REJECT_UNIT", "b")
				}
				outputs := []Output{
					{Name: "later", Services: []interface{}{"c"}},
					{Name: "both", Services: []interface{}{"b", "a"}},
					{Name: "shared", Services: []interface{}{"b"}},
					{Name: "independent", Services: []interface{}{"a"}},
					{Name: "no-action"},
				}
				for i := range outputs {
					path := checkpointFile(t, dir, outputs[i].Name, "new")
					outputs[i].Path = path
					m.hashStore.Hashes[path] = SecretHash{Path: path, Hash: "prior"}
				}
				if err := m.hashStore.save(); err != nil {
					t.Fatal(err)
				}
				err := m.ProcessOutputChanges(outputs)
				if (err == nil) != keepGoing {
					t.Errorf("unexpected dispatch result: %v", err)
				}
				reloaded, err := NewHashStore(m.hashStore.filePath)
				if err != nil {
					t.Fatal(err)
				}
				for _, output := range outputs {
					wantAdvance := output.Name == "no-action" || output.Name == "independent" || (keepGoing && output.Name == "later")
					for location, store := range map[string]*HashStore{"memory": m.hashStore, "disk": reloaded} {
						entry, exists := store.Hashes[output.Path]
						if !exists || (entry.Hash != "prior") != wantAdvance {
							t.Errorf("%s: wrong checkpoint for %s", location, output.Name)
						}
					}
				}
				want := "--no-block try-restart a\n"
				if failure == "dispatch" || keepGoing {
					want += "--no-block try-restart b\n"
				}
				if keepGoing {
					want += "--no-block try-restart c\n"
				}
				if got, err := os.ReadFile(filepath.Join(dir, "actions")); err != nil || string(got) != want {
					t.Errorf("dispatch order = %q, want %q: %v", got, want, err)
				}
			})
		}
	}
}

func TestCheckpointWithoutActions(t *testing.T) {
	dir := t.TempDir()
	m := checkpointManager(t, dir, false)
	path := checkpointFile(t, dir, "output", "fixture")
	if err := m.ProcessOutputChanges([]Output{{Name: "plain", Path: path}}); err != nil {
		t.Fatal(err)
	}
	store, err := NewHashStore(m.hashStore.filePath)
	if err != nil || store.Hashes[path].Hash == "" {
		t.Fatal("output without services was not checkpointed")
	}
}

func TestCheckpointDetectionDisabled(t *testing.T) {
	dir := t.TempDir()
	m := checkpointManager(t, dir, false)
	m.config.ChangeDetection.Enable = false
	m.hashStore = nil
	checkpointFile(t, dir, "app.status", "ActiveState=active\n")
	outputs := []Output{{Name: "field", Path: filepath.Join(dir, "not-read"), Services: []interface{}{"app"}}}
	for range 2 {
		if err := m.ProcessOutputChanges(outputs); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(dir, "actions")); err != nil || string(got) != "--no-block try-restart app\n--no-block try-restart app\n" {
		t.Fatal("disabled detection must dispatch every time")
	}
	if _, err := os.Stat(filepath.Join(dir, "state.json")); !os.IsNotExist(err) {
		t.Fatal("disabled detection created state")
	}
}

func TestCheckpointRecoveryRejected(t *testing.T) {
	dir := t.TempDir()
	m := checkpointManager(t, dir, true)
	path := checkpointFile(t, dir, "output", "new")
	checkpointFile(t, dir, "app.status", "ActiveState=failed\n")
	t.Setenv("FAKE_REJECT_UNIT", "app")
	if err := m.ProcessOutputChanges([]Output{{Name: "field", Path: path, Services: []interface{}{"app"}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "actions")); err != nil || string(got) != "--no-block start app\n" {
		t.Fatal("expected one recovery start instead of a restart")
	}
	if _, err := os.Stat(m.hashStore.filePath); !os.IsNotExist(err) || len(m.hashStore.Hashes) != 0 {
		t.Fatal("rejected recovery advanced state")
	}
}

func TestCheckpointSaveFailure(t *testing.T) {
	dir := t.TempDir()
	m := checkpointManager(t, dir, false)
	path := checkpointFile(t, dir, "output", "new")
	checkpointFile(t, dir, "app.status", "ActiveState=active\n")
	// Renaming a regular file over a directory fails even as root.
	m.hashStore.filePath = filepath.Join(dir, "blocked")
	if err := os.Mkdir(m.hashStore.filePath, 0700); err != nil {
		t.Fatal(err)
	}
	outputs := []Output{{Name: "field", Path: path, Services: []interface{}{"app"}}}
	if got, err := m.ApplyOutputChanges(outputs); err == nil || got != (Outcome{Accepted: 1, SaveErrors: 1}) {
		t.Errorf("expected accepted dispatch with failed persistence, got %+v, %v", got, err)
	}
	if len(m.hashStore.Hashes) != 0 {
		t.Error("failed persistence advanced in-memory state")
	}
	m.hashStore.filePath = filepath.Join(dir, "state.json")
	if err := m.ProcessOutputChanges(outputs); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "actions")); err != nil || string(got) != "--no-block try-restart app\n--no-block try-restart app\n" {
		t.Fatal("accepted dispatch did not repeat after persistence failure")
	}
}
