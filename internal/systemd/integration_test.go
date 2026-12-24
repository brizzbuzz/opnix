package systemd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
)

// mockSystemdIntegration creates a test systemd integration config
func mockSystemdIntegration(t *testing.T) config.SystemdIntegration {
	return config.SystemdIntegration{
		Enable:          true,
		Services:        []string{"caddy", "postgresql"},
		RestartOnChange: true,
		ChangeDetection: config.ChangeDetection{
			Enable:   true,
			HashFile: filepath.Join(t.TempDir(), "test-hashes.json"),
		},
		ErrorHandling: config.ErrorHandling{
			RollbackOnFailure: false,
			ContinueOnError:   true,
			MaxRetries:        3,
		},
	}
}

func TestNewManager(t *testing.T) {
	// Test with systemctl available (most systems)
	cfg := mockSystemdIntegration(t)
	manager, err := NewManager(cfg)

	if err != nil {
		// If systemctl is not available, skip this test
		t.Skipf("systemctl not available, skipping test: %v", err)
		return
	}

	if manager == nil {
		t.Fatal("Expected manager to be created, got nil")
	}

	if manager.config.Enable != cfg.Enable {
		t.Errorf("Expected Enable=%v, got %v", cfg.Enable, manager.config.Enable)
	}

	if len(manager.config.Services) != len(cfg.Services) {
		t.Errorf("Expected %d services, got %d", len(cfg.Services), len(manager.config.Services))
	}
}

func TestHashStore(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")

	// Test creating new hash store
	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}

	if store == nil {
		t.Fatal("Expected hash store to be created, got nil")
	}

	if len(store.Hashes) != 0 {
		t.Errorf("Expected empty hash store, got %d entries", len(store.Hashes))
	}

	// Test saving and loading
	testPath := "/test/path"
	testHash := SecretHash{
		Path:         testPath,
		Hash:         "abc123",
		LastModified: time.Now(),
	}

	store.Hashes[testPath] = testHash

	if err := store.save(); err != nil {
		t.Fatalf("Failed to save hash store: %v", err)
	}

	// Load from disk
	store2, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to load hash store: %v", err)
	}

	if len(store2.Hashes) != 1 {
		t.Errorf("Expected 1 hash entry, got %d", len(store2.Hashes))
	}

	if stored, exists := store2.Hashes[testPath]; !exists {
		t.Error("Expected stored hash to exist")
	} else if stored.Hash != testHash.Hash {
		t.Errorf("Expected hash %s, got %s", testHash.Hash, stored.Hash)
	}
}

func TestHashStoreChangeDetection(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")
	testFile := filepath.Join(tempDir, "test-secret.txt")

	// Create test file
	content1 := "secret-content-v1"
	if err := os.WriteFile(testFile, []byte(content1), 0600); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}

	// First check - should detect change (new file)
	changed, err := store.hasChanged(testFile)
	if err != nil {
		t.Fatalf("Failed to check for changes: %v", err)
	}

	if !changed {
		t.Error("Expected change to be detected for new file")
	}

	// Second check with same content - should not detect change
	changed, err = store.hasChanged(testFile)
	if err != nil {
		t.Fatalf("Failed to check for changes: %v", err)
	}

	if changed {
		t.Error("Expected no change to be detected for same content")
	}

	// Modify file content
	content2 := "secret-content-v2"
	if err := os.WriteFile(testFile, []byte(content2), 0600); err != nil {
		t.Fatalf("Failed to update test file: %v", err)
	}

	// Should detect change
	changed, err = store.hasChanged(testFile)
	if err != nil {
		t.Fatalf("Failed to check for changes: %v", err)
	}

	if !changed {
		t.Error("Expected change to be detected for modified content")
	}
}

func TestHashStoreDetectsBinaryChanges(t *testing.T) {
	tempDir := t.TempDir()
	secretPath := filepath.Join(tempDir, "binary-secret")
	store, err := NewHashStore(filepath.Join(tempDir, "hashes.json"))
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}

	first := []byte{0x00, 0xff, 0xfe, 0x80, 0x01}
	if err := os.WriteFile(secretPath, first, 0600); err != nil {
		t.Fatalf("Failed to write binary secret: %v", err)
	}
	if changed, err := store.hasChanged(secretPath); err != nil || !changed {
		t.Fatalf("Expected initial binary content to be detected, changed=%v err=%v", changed, err)
	}
	if changed, err := store.hasChanged(secretPath); err != nil || changed {
		t.Fatalf("Expected identical binary content to be unchanged, changed=%v err=%v", changed, err)
	}

	second := append([]byte(nil), first...)
	second[2] = 0xfd
	if err := os.WriteFile(secretPath, second, 0600); err != nil {
		t.Fatalf("Failed to update binary secret: %v", err)
	}
	if changed, err := store.hasChanged(secretPath); err != nil || !changed {
		t.Fatalf("Expected binary byte change to be detected, changed=%v err=%v", changed, err)
	}
}

func TestExtractServiceActions(t *testing.T) {
	cfg := mockSystemdIntegration(t)
	manager := &Manager{config: cfg}

	tests := []struct {
		name          string
		secret        config.Secret
		expectedCount int
		expectedNames []string
		expectError   bool
	}{
		{
			name: "simple service list",
			secret: config.Secret{
				Path:      "test/secret",
				Reference: "op://vault/item/field",
				Services:  []interface{}{"caddy", "nginx"},
			},
			expectedCount: 2,
			expectedNames: []string{"caddy", "nginx"},
			expectError:   false,
		},
		{
			name: "advanced service config",
			secret: config.Secret{
				Path:      "test/secret",
				Reference: "op://vault/item/field",
				Services: map[string]interface{}{
					"postgresql": map[string]interface{}{
						"restart": true,
						"after":   []interface{}{"opnix-secrets.service"},
					},
					"backup-service": map[string]interface{}{
						"restart": false,
						"signal":  "SIGHUP",
					},
				},
			},
			expectedCount: 2,
			expectedNames: []string{"postgresql", "backup-service"},
			expectError:   false,
		},
		{
			name: "no services",
			secret: config.Secret{
				Path:      "test/secret",
				Reference: "op://vault/item/field",
				Services:  nil,
			},
			expectedCount: 0,
			expectedNames: []string{},
			expectError:   false,
		},
		{
			name: "invalid services type",
			secret: config.Secret{
				Path:      "test/secret",
				Reference: "op://vault/item/field",
				Services:  "invalid-type",
			},
			expectedCount: 0,
			expectedNames: []string{},
			expectError:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actions, err := manager.ExtractServiceActions(tt.secret, "test-secret")

			if tt.expectError {
				if err == nil {
					t.Error("Expected error but got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}

			if len(actions) != tt.expectedCount {
				t.Errorf("Expected %d actions, got %d", tt.expectedCount, len(actions))
			}

			// Check that all expected service names are present
			actionNames := make(map[string]bool)
			for _, action := range actions {
				actionNames[action.Name] = true
			}

			for _, expectedName := range tt.expectedNames {
				if !actionNames[expectedName] {
					t.Errorf("Expected service %s not found in actions", expectedName)
				}
			}
		})
	}
}

func TestServiceActionConfiguration(t *testing.T) {
	cfg := mockSystemdIntegration(t)
	manager := &Manager{config: cfg}

	secret := config.Secret{
		Path:      "test/secret",
		Reference: "op://vault/item/field",
		Services: map[string]interface{}{
			"postgresql": map[string]interface{}{
				"restart": true,
				"after":   []interface{}{"opnix-secrets.service", "network.target"},
			},
			"backup-service": map[string]interface{}{
				"restart": false,
				"signal":  "SIGHUP",
			},
		},
	}

	actions, err := manager.ExtractServiceActions(secret, "test-secret")
	if err != nil {
		t.Fatalf("Failed to extract service actions: %v", err)
	}

	if len(actions) != 2 {
		t.Fatalf("Expected 2 actions, got %d", len(actions))
	}

	// Find postgresql action
	var pgAction *ServiceAction
	var backupAction *ServiceAction

	for i := range actions {
		switch actions[i].Name {
		case "postgresql":
			pgAction = &actions[i]
		case "backup-service":
			backupAction = &actions[i]
		}
	}

	if pgAction == nil {
		t.Fatal("postgresql action not found")
	}

	if !pgAction.Restart {
		t.Error("Expected postgresql to have restart=true")
	}

	if len(pgAction.After) != 2 {
		t.Errorf("Expected postgresql to have 2 dependencies, got %d", len(pgAction.After))
	}

	if backupAction == nil {
		t.Fatal("backup-service action not found")
	}

	if backupAction.Restart {
		t.Error("Expected backup-service to have restart=false")
	}

	if backupAction.Signal != "SIGHUP" {
		t.Errorf("Expected backup-service signal=SIGHUP, got %s", backupAction.Signal)
	}
}

func TestManagerDryRun(t *testing.T) {
	cfg := mockSystemdIntegration(t)
	manager, err := NewManager(cfg)
	if err != nil {
		t.Skipf("systemctl not available, skipping test: %v", err)
		return
	}

	// Enable dry run
	manager.SetDryRun(true)

	action := ServiceAction{
		Name:    "test-service",
		Restart: true,
	}

	// Should not fail in dry run mode even if service doesn't exist
	err = manager.executeServiceAction(action)
	if err != nil {
		t.Errorf("Expected no error in dry run mode, got: %v", err)
	}
}

func TestProcessSecretChanges(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")

	cfg := config.SystemdIntegration{
		Enable:          true,
		RestartOnChange: true,
		ChangeDetection: config.ChangeDetection{
			Enable:   true,
			HashFile: hashFile,
		},
		ErrorHandling: config.ErrorHandling{
			ContinueOnError: true,
			MaxRetries:      1,
		},
	}

	manager, err := NewManager(cfg)
	if err != nil {
		t.Skipf("systemctl not available, skipping test: %v", err)
		return
	}

	// Enable dry run to avoid actual systemctl calls
	manager.SetDryRun(true)

	// Create test secret file
	testSecretPath := filepath.Join(tempDir, "test-secret.txt")
	if err := os.WriteFile(testSecretPath, []byte("secret-content"), 0600); err != nil {
		t.Fatalf("Failed to create test secret: %v", err)
	}

	secrets := []config.Secret{
		{
			Path:      "test/secret",
			Reference: "op://vault/item/field",
			Services:  []interface{}{"test-service"},
		},
	}

	secretPaths := map[string]string{
		"secret[0]:test/secret": testSecretPath,
	}

	// Process changes - should not fail in dry run
	err = manager.ProcessSecretChanges(secrets, secretPaths)
	if err != nil {
		t.Errorf("ProcessSecretChanges failed: %v", err)
	}

	// Check that hash store was created and saved
	if _, err := os.Stat(hashFile); os.IsNotExist(err) {
		t.Error("Expected hash file to be created")
	}
}

func TestProcessSecretChangesRecoversDependencyBlockedServices(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")
	logFile := filepath.Join(tempDir, "systemctl.log")
	fakeSystemctl := writeFakeSystemctl(t, tempDir)

	t.Setenv("FAKE_SYSTEMCTL_DIR", tempDir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", logFile)

	if err := os.WriteFile(filepath.Join(tempDir, "test-service.status"), []byte("ActiveState=inactive\nSubState=dead\nResult=dependency\n"), 0600); err != nil {
		t.Fatalf("Failed to write fake service status: %v", err)
	}

	secretPath := filepath.Join(tempDir, "test-secret.txt")
	if err := os.WriteFile(secretPath, []byte("secret-content"), 0600); err != nil {
		t.Fatalf("Failed to create test secret: %v", err)
	}

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}
	if _, err := store.hasChanged(secretPath); err != nil {
		t.Fatalf("Failed to seed hash store: %v", err)
	}
	if err := store.save(); err != nil {
		t.Fatalf("Failed to save seeded hash store: %v", err)
	}

	manager := &Manager{
		config: config.SystemdIntegration{
			Enable:          true,
			RestartOnChange: true,
			ChangeDetection: config.ChangeDetection{
				Enable:   true,
				HashFile: hashFile,
			},
			ErrorHandling: config.ErrorHandling{
				ContinueOnError: true,
				MaxRetries:      1,
			},
		},
		hashStore: store,
		systemctl: fakeSystemctl,
	}

	secrets := []config.Secret{{
		Path:      "test/secret",
		Reference: "op://vault/item/field",
		Services:  []interface{}{"test-service"},
	}}

	secretPaths := map[string]string{
		"secret[0]:test/secret": secretPath,
	}

	if err := manager.ProcessSecretChanges(secrets, secretPaths); err != nil {
		t.Fatalf("ProcessSecretChanges failed: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read fake systemctl log: %v", err)
	}

	if string(logContent) != "--no-block start test-service\n" {
		t.Fatalf("expected dependency-blocked service to be started, got %q", string(logContent))
	}
}

func TestProcessSecretChangesRestartsChangedServicesWithoutBlocking(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")
	logFile := filepath.Join(tempDir, "systemctl.log")
	fakeSystemctl := writeFakeSystemctl(t, tempDir)

	t.Setenv("FAKE_SYSTEMCTL_DIR", tempDir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", logFile)

	secretPath := filepath.Join(tempDir, "test-secret.txt")
	if err := os.WriteFile(secretPath, []byte("old-secret-content"), 0600); err != nil {
		t.Fatalf("Failed to create test secret: %v", err)
	}

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}
	if _, err := store.hasChanged(secretPath); err != nil {
		t.Fatalf("Failed to seed hash store: %v", err)
	}
	if err := store.save(); err != nil {
		t.Fatalf("Failed to save seeded hash store: %v", err)
	}

	if err := os.WriteFile(secretPath, []byte("new-secret-content"), 0600); err != nil {
		t.Fatalf("Failed to update test secret: %v", err)
	}

	manager := &Manager{
		config: config.SystemdIntegration{
			Enable:          true,
			RestartOnChange: true,
			ChangeDetection: config.ChangeDetection{
				Enable:   true,
				HashFile: hashFile,
			},
			ErrorHandling: config.ErrorHandling{
				ContinueOnError: true,
				MaxRetries:      1,
			},
		},
		hashStore: store,
		systemctl: fakeSystemctl,
	}

	secrets := []config.Secret{{
		Path:      "test/secret",
		Reference: "op://vault/item/field",
		Services:  []interface{}{"test-service"},
	}}

	secretPaths := map[string]string{
		"secret[0]:test/secret": secretPath,
	}

	if err := manager.ProcessSecretChanges(secrets, secretPaths); err != nil {
		t.Fatalf("ProcessSecretChanges failed: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read fake systemctl log: %v", err)
	}

	if string(logContent) != "--no-block try-restart test-service\n" {
		t.Fatalf("expected changed service to be restarted without blocking, got %q", string(logContent))
	}
}

func TestProcessSecretChangesStartsChangedDependencyBlockedServices(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")
	logFile := filepath.Join(tempDir, "systemctl.log")
	fakeSystemctl := writeFakeSystemctl(t, tempDir)

	t.Setenv("FAKE_SYSTEMCTL_DIR", tempDir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", logFile)

	if err := os.WriteFile(filepath.Join(tempDir, "test-service.status"), []byte("ActiveState=inactive\nSubState=dead\nResult=dependency\n"), 0600); err != nil {
		t.Fatalf("Failed to write fake service status: %v", err)
	}

	secretPath := filepath.Join(tempDir, "test-secret.txt")
	if err := os.WriteFile(secretPath, []byte("old-secret-content"), 0600); err != nil {
		t.Fatalf("Failed to create test secret: %v", err)
	}

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}
	if _, err := store.hasChanged(secretPath); err != nil {
		t.Fatalf("Failed to seed hash store: %v", err)
	}
	if err := store.save(); err != nil {
		t.Fatalf("Failed to save seeded hash store: %v", err)
	}

	if err := os.WriteFile(secretPath, []byte("new-secret-content"), 0600); err != nil {
		t.Fatalf("Failed to update test secret: %v", err)
	}

	manager := &Manager{
		config: config.SystemdIntegration{
			Enable:          true,
			RestartOnChange: true,
			ChangeDetection: config.ChangeDetection{
				Enable:   true,
				HashFile: hashFile,
			},
			ErrorHandling: config.ErrorHandling{
				ContinueOnError: true,
				MaxRetries:      1,
			},
		},
		hashStore: store,
		systemctl: fakeSystemctl,
	}

	secrets := []config.Secret{{
		Path:      "test/secret",
		Reference: "op://vault/item/field",
		Services:  []interface{}{"test-service"},
	}}

	secretPaths := map[string]string{
		"secret[0]:test/secret": secretPath,
	}

	if err := manager.ProcessSecretChanges(secrets, secretPaths); err != nil {
		t.Fatalf("ProcessSecretChanges failed: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("Failed to read fake systemctl log: %v", err)
	}

	if string(logContent) != "--no-block start test-service\n" {
		t.Fatalf("expected changed dependency-blocked service to be started, got %q", string(logContent))
	}
}

func TestProcessSecretChangesSkipsHealthyServicesWhenUnchanged(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "test-hashes.json")
	logFile := filepath.Join(tempDir, "systemctl.log")
	fakeSystemctl := writeFakeSystemctl(t, tempDir)

	t.Setenv("FAKE_SYSTEMCTL_DIR", tempDir)
	t.Setenv("FAKE_SYSTEMCTL_LOG", logFile)

	if err := os.WriteFile(filepath.Join(tempDir, "test-service.status"), []byte("ActiveState=active\nSubState=running\nResult=success\n"), 0600); err != nil {
		t.Fatalf("Failed to write fake service status: %v", err)
	}

	secretPath := filepath.Join(tempDir, "test-secret.txt")
	if err := os.WriteFile(secretPath, []byte("secret-content"), 0600); err != nil {
		t.Fatalf("Failed to create test secret: %v", err)
	}

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}
	if _, err := store.hasChanged(secretPath); err != nil {
		t.Fatalf("Failed to seed hash store: %v", err)
	}
	if err := store.save(); err != nil {
		t.Fatalf("Failed to save seeded hash store: %v", err)
	}

	manager := &Manager{
		config: config.SystemdIntegration{
			Enable:          true,
			RestartOnChange: true,
			ChangeDetection: config.ChangeDetection{
				Enable:   true,
				HashFile: hashFile,
			},
			ErrorHandling: config.ErrorHandling{
				ContinueOnError: true,
				MaxRetries:      1,
			},
		},
		hashStore: store,
		systemctl: fakeSystemctl,
	}

	secrets := []config.Secret{{
		Path:      "test/secret",
		Reference: "op://vault/item/field",
		Services:  []interface{}{"test-service"},
	}}

	secretPaths := map[string]string{
		"secret[0]:test/secret": secretPath,
	}

	if err := manager.ProcessSecretChanges(secrets, secretPaths); err != nil {
		t.Fatalf("ProcessSecretChanges failed: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Failed to read fake systemctl log: %v", err)
	}

	if len(logContent) != 0 {
		t.Fatalf("expected no systemctl action for healthy service, got %q", string(logContent))
	}
}

func TestSignalServiceAction(t *testing.T) {
	for _, tc := range []struct {
		name, signal, failure, policy string
		attempts                      int
		wantErr                       bool
	}{
		{"omitted", "SIGHUP", "", `{}`, 1, false},
		{"zero", "SIGHUP", "always", `{"maxRetries":0}`, 1, true},
		{"success", "SIGHUP", "", `{"maxRetries":1}`, 1, false},
		{"invalid signal", "NOT A SIGNAL", "", `{"maxRetries":1}`, 1, true},
		{"failed dispatch", "SIGHUP", "always", `{"maxRetries":1}`, 1, true},
		{"retry", "SIGHUP", "once", `{"maxRetries":3}`, 2, false},
		{"exhausted", "SIGHUP", "always", `{"maxRetries":3}`, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "args")
			t.Setenv("PATH", dir) // Never fall back to a host kill or systemctl.
			t.Setenv("FAKE_SYSTEMCTL_LOG", log)
			t.Setenv("FAKE_FAILURE", tc.failure)
			var cfg config.SystemdIntegration
			if err := json.Unmarshal([]byte(tc.policy), &cfg.ErrorHandling); err != nil {
				t.Fatal(err)
			}
			m := &Manager{config: cfg, systemctl: writeFakeSystemctl(t, dir)}
			action := ServiceAction{Name: "app.service", Signal: tc.signal, Restart: true}
			synctest.Test(t, func(t *testing.T) {
				if err := m.processServiceActions([]ServiceAction{action}); (err != nil) != tc.wantErr {
					t.Errorf("dispatch error = %v, want error = %t", err, tc.wantErr)
				}
			})
			got, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			argv := "kill\n--kill-whom=main\n--signal=" + tc.signal + "\n--\napp.service\n"
			want := strings.Repeat(argv, tc.attempts)
			if string(got) != want {
				t.Errorf("argv = %q, want %q", got, want)
			}
		})
	}
}

func writeFakeSystemctl(t *testing.T, tempDir string) string {
	t.Helper()

	scriptPath := filepath.Join(tempDir, "systemctl")
	script := `#!/bin/sh
set -eu

case "$1" in
  kill)
    failure=$FAKE_FAILURE
    if [ "$failure" = once ] && [ -s "$FAKE_SYSTEMCTL_LOG" ]; then
      failure=""
    fi
    printf '%s\n' "$@" >> "$FAKE_SYSTEMCTL_LOG"
    [ "$3" = "--signal=SIGHUP" ] && [ -z "$failure" ] || exit 1
    ;;
  show)
    cat "$FAKE_SYSTEMCTL_DIR/$2.status"
    ;;
  --no-block)
    printf '%s %s %s\n' "$1" "$2" "$3" >> "$FAKE_SYSTEMCTL_LOG"
    ;;
  start|restart|reload|try-restart)
    printf '%s %s\n' "$1" "$2" >> "$FAKE_SYSTEMCTL_LOG"
    ;;
  cat)
    exit 0
    ;;
  *)
    echo "unsupported command: $1" >&2
    exit 1
    ;;
esac
`

	if err := os.WriteFile(scriptPath, []byte(script), 0755); err != nil {
		t.Fatalf("Failed to write fake systemctl script: %v", err)
	}

	return scriptPath
}

func TestHashStoreFileOperations(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "nested", "dir", "hashes.json")

	// Should create nested directories
	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store with nested path: %v", err)
	}

	if info, err := os.Stat(filepath.Dir(hashFile)); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("new state directory is not private")
	}

	// Add a hash and save
	store.Hashes["test"] = SecretHash{
		Path:         "test",
		Hash:         "testhash",
		LastModified: time.Now(),
	}

	if err := store.save(); err != nil {
		t.Fatalf("Failed to save hash store: %v", err)
	}

	// Verify file was created
	if info, err := os.Stat(hashFile); err != nil || info.Mode().Perm() != 0600 {
		t.Error("Hash file was not created privately")
	}

	// Verify content is valid JSON
	data, err := os.ReadFile(hashFile)
	if err != nil {
		t.Fatalf("Failed to read hash file: %v", err)
	}

	var parsed HashStore
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Hash file contains invalid JSON: %v", err)
	}

	if len(parsed.Hashes) != 1 {
		t.Errorf("Expected 1 hash in file, got %d", len(parsed.Hashes))
	}
}

func TestCalculateHash(t *testing.T) {
	tempDir := t.TempDir()
	hashFile := filepath.Join(tempDir, "hashes.json")
	testFile := filepath.Join(tempDir, "test-file.txt")

	store, err := NewHashStore(hashFile)
	if err != nil {
		t.Fatalf("Failed to create hash store: %v", err)
	}

	// Create test file
	content := "test content for hashing"
	if err := os.WriteFile(testFile, []byte(content), 0600); err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Calculate hash
	hash1, err := store.calculateHash(testFile)
	if err != nil {
		t.Fatalf("Failed to calculate hash: %v", err)
	}

	if hash1 == "" {
		t.Error("Expected non-empty hash")
	}

	// Calculate hash again - should be the same
	hash2, err := store.calculateHash(testFile)
	if err != nil {
		t.Fatalf("Failed to calculate hash second time: %v", err)
	}

	if hash1 != hash2 {
		t.Errorf("Expected same hash, got %s and %s", hash1, hash2)
	}

	// Modify file and calculate hash - should be different
	if err := os.WriteFile(testFile, []byte(content+" modified"), 0600); err != nil {
		t.Fatalf("Failed to modify test file: %v", err)
	}

	hash3, err := store.calculateHash(testFile)
	if err != nil {
		t.Fatalf("Failed to calculate hash after modification: %v", err)
	}

	if hash1 == hash3 {
		t.Error("Expected different hash after file modification")
	}
}
