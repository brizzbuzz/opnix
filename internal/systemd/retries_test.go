package systemd

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

// Each child uses a fresh manager. Only the outputs and checkpoint file survive
// between runs, just as they do between scheduled invocations.
func TestNotificationRetries(t *testing.T) {
	if dir := os.Getenv("OPNIX_TEST_RETRY_DIR"); dir != "" {
		runNotificationAttempt(t, dir)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const (
		independent = "--no-block try-restart a\n"
		partial     = "--no-block try-restart b\n"
		restart     = "--no-block try-restart c\n"
		signal      = "kill\n--kill-whom=main\n--signal=SIGHUP\n--\nc\n"
	)
	for _, policy := range []string{"strict", "continue"} {
		for _, tc := range []struct{ name, retryContent, action string }{
			{"same bytes", "rotation", restart},
			{"signal", "rotation", signal},
			{"newer bytes", "newer", restart},
			{"reverted bytes", "original", restart},
		} {
			t.Run(policy+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				writeFakeSystemctl(t, dir)
				for _, unit := range []string{"a", "b", "c"} {
					checkpointFile(t, dir, unit+".status", "ActiveState=active\n")
				}
				checkpointFile(t, dir, "independent", "unrelated")
				path := checkpointFile(t, dir, "shared", "original")
				seededHashStore(t, filepath.Join(dir, "state.json"), path)
				attempt := func(label, content, reject, want string) {
					t.Helper()
					checkpointFile(t, dir, "shared", content)
					log := checkpointFile(t, dir, "actions", "")
					cmd := exec.Command(executable, "-test.run=^TestNotificationRetries$")
					cmd.Env = []string{
						"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
						"OPNIX_TEST_RETRY_DIR=" + dir,
						"OPNIX_TEST_POLICY=" + policy,
						"OPNIX_TEST_ACTION=" + tc.name,
						"FAKE_SYSTEMCTL_DIR=" + dir,
						"FAKE_SYSTEMCTL_LOG=" + log,
						"FAKE_REJECT_UNIT=" + reject,
						"FAKE_FAILURE=" + reject,
					}
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("run %s: %v: %s", label, err, out)
					}
					if got, err := os.ReadFile(log); err != nil || string(got) != want {
						t.Fatalf("run %s: got %q, want %q: %v", label, got, want, err)
					}
				}
				attempt("A", "rotation", "c", independent+partial+tc.action)
				attempt("B", tc.retryContent, "", partial+tc.action)
				attempt("C", tc.retryContent, "", "")
			})
		}
	}
}

func runNotificationAttempt(t *testing.T, dir string) {
	t.Helper()
	keepGoing := os.Getenv("OPNIX_TEST_POLICY") == "continue"
	m, err := NewManager(config.SystemdIntegration{
		Enable:          true,
		RestartOnChange: true,
		ChangeDetection: config.ChangeDetection{Enable: true, HashFile: filepath.Join(dir, "state.json")},
		ErrorHandling:   config.ErrorHandling{ContinueOnError: keepGoing, MaxRetries: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.systemctl != filepath.Join(dir, "systemctl") {
		t.Fatal("refusing to call a non-fixture systemctl")
	}
	services := map[string]interface{}{"b": nil, "c": nil}
	if os.Getenv("OPNIX_TEST_ACTION") == "signal" {
		services["c"] = map[string]interface{}{"signal": "SIGHUP"}
	}
	err = m.ProcessOutputChanges([]Output{
		{Name: "template:shared", Path: filepath.Join(dir, "shared"), Services: services},
		{Name: "field", Path: filepath.Join(dir, "independent"), Services: []interface{}{"a"}},
	})
	wantErr := !keepGoing && os.Getenv("FAKE_REJECT_UNIT") != ""
	if (err != nil) != wantErr {
		t.Fatalf("dispatch error = %v, want error = %t", err, wantErr)
	}
}
