package systemd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSharedUnitRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		valid        bool
	}{
		{"healthy", "ActiveState=active\nResult=success\n", true},
		{"malformed", "SubState=dead\nResult=dependency\n", false},
		{"unavailable", "", false}, // No status file: fake systemctl show exits nonzero.
	} {
		for _, keepGoing := range []bool{false, true} {
			for _, reverse := range []bool{false, true} {
				name := tc.name + "/strict"
				if keepGoing {
					name = tc.name + "/continue"
				}
				if reverse {
					name += "/reversed"
				}
				t.Run(name, func(t *testing.T) {
					checkSharedUnitRecovery(t, tc.status, tc.valid, keepGoing, reverse)
				})
			}
		}
	}
}

func checkSharedUnitRecovery(t *testing.T, status string, statusOK, keepGoing, reverse bool) {
	t.Helper()
	dir := t.TempDir()
	m := checkpointManager(t, dir, keepGoing)
	checkpointFile(t, dir, "blocked.status", "ActiveState=inactive\nResult=dependency\n")
	checkpointFile(t, dir, "failed.status", "ActiveState=failed\nResult=exit-code\n")
	checkpointFile(t, dir, "healthy.status", "ActiveState=active\nResult=success\n")
	checkpointFile(t, dir, "stopped.status", "ActiveState=inactive\nResult=success\n")
	if status != "" {
		checkpointFile(t, dir, "consumer.status", status)
	}

	// Only consumer has changed input. Recovery for the other units
	// must not depend on dispatching a change action.
	field := checkpointFile(t, dir, "field", "same")
	template := checkpointFile(t, dir, "rendered", "same")
	m.hashStore = seededHashStore(t, m.hashStore.filePath, field)
	m.hashStore = seededHashStore(t, m.hashStore.filePath, template)
	changed := checkpointFile(t, dir, "rotated", "new")
	outputs := []Output{
		{Name: "field", Path: field, Services: []string{"stopped", "failed", "blocked", "healthy", "consumer", "failed"}},
		{Name: "template:app", Path: template, Services: map[string]any{
			"failed.service": nil, "healthy": nil, "blocked": nil, "stopped": nil, "consumer": nil,
		}},
		{Name: "rotated", Path: changed, Services: []string{"consumer", "consumer"}},
	}
	if reverse {
		slices.Reverse(outputs)
	}

	stop := !statusOK && !keepGoing
	if err := m.ProcessOutputChanges(outputs); (err != nil) != stop {
		t.Fatalf("unexpected dispatch result: %v", err)
	}
	probes := "blocked\nconsumer\n"
	actions := "--no-block start blocked\n"
	if !stop {
		probes += "failed\nhealthy\nstopped\n"
		actions += "--no-block try-restart consumer\n--no-block start failed\n"
	}
	for file, want := range map[string]string{"probes": probes, "actions": actions} {
		got, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", file, got, err, want)
		}
	}
	if _, acknowledged := m.hashStore.Hashes[changed]; acknowledged != statusOK {
		t.Errorf("acknowledged = %t, want %t", acknowledged, statusOK)
	}
}
