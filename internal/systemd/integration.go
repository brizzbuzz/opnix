package systemd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/errors"
)

// ServiceAction defines how to handle a service when secrets change
type ServiceAction struct {
	Name    string
	Start   bool
	Restart bool
	Signal  string
	After   []string
}

// Output identifies a processed file and the services associated with it.
type Output struct {
	Name     string
	Path     string
	Services interface{}
}

// SecretOutputs converts the legacy secret configuration and path map to outputs.
func SecretOutputs(secrets []config.Secret, paths map[string]string) []Output {
	outputs := make([]Output, 0, len(secrets))
	for i, secret := range secrets {
		name := fmt.Sprintf("secret[%d]:%s", i, secret.Path)
		path := paths[name]
		if path == "" && filepath.IsAbs(secret.Path) {
			path = secret.Path
		}
		outputs = append(outputs, Output{Name: name, Path: path, Services: secret.Services})
	}
	return outputs
}

type serviceStatus struct {
	ActiveState string
	SubState    string
	Result      string
}

// SecretHash represents a stored hash of a secret's content
type SecretHash struct {
	Path         string    `json:"path"`
	Hash         string    `json:"hash"`
	LastModified time.Time `json:"lastModified"`
}

// HashStore manages secret content hashes for change detection
type HashStore struct {
	Hashes   map[string]SecretHash `json:"hashes"`
	filePath string
}

// Manager handles systemd service integration and change detection
type Manager struct {
	config    config.SystemdIntegration
	hashStore *HashStore
	dryRun    bool
	systemctl string
}

// NewManager creates a new systemd integration manager
func NewManager(cfg config.SystemdIntegration) (*Manager, error) {
	// Find systemctl binary
	systemctl, err := exec.LookPath("systemctl")
	if err != nil {
		return nil, errors.FileOperationError(
			"Finding systemctl binary",
			"systemctl",
			"systemctl not found in PATH - systemd integration requires systemd",
			err,
		)
	}

	// Initialize hash store if change detection is enabled
	var hashStore *HashStore
	if cfg.ChangeDetection.Enable {
		hashStore, err = NewHashStore(cfg.ChangeDetection.HashFile)
		if err != nil {
			return nil, err
		}
	}

	return &Manager{
		config:    cfg,
		hashStore: hashStore,
		systemctl: systemctl,
	}, nil
}

// NewHashStore loads existing change state. Only an absent file starts empty.
func NewHashStore(filePath string) (*HashStore, error) {
	if err := os.MkdirAll(filepath.Dir(filePath), 0700); err != nil {
		return nil, errors.FileOperationError("Creating hash store directory", filepath.Dir(filePath),
			"Failed to create directory for hash store", err)
	}
	store := &HashStore{filePath: filePath}
	info, err := os.Lstat(filePath)
	if os.IsNotExist(err) {
		store.Hashes = make(map[string]SecretHash)
		return store, nil
	}
	if err != nil {
		return nil, errors.FileOperationError("Loading hash store", filePath, "Cannot inspect change state", err)
	}
	// Preserve existing symlinks by loading and replacing their actual target.
	// A dangling link is not a missing store.
	if info.Mode()&os.ModeSymlink != 0 {
		store.filePath, err = filepath.EvalSymlinks(filePath)
		if err != nil {
			return nil, errors.FileOperationError("Loading hash store", filePath, "Cannot resolve change state link", err)
		}
		info, err = os.Lstat(store.filePath)
		if err != nil {
			return nil, errors.FileOperationError("Loading hash store", filePath, "Cannot inspect change state target", err)
		}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 {
		return nil, errors.ConfigError("Loading hash store", "Change state must be a regular file with a single hard link", nil)
	}
	if err := store.load(info); err != nil {
		return nil, err
	}
	return store, nil
}

func (hs *HashStore) load(info os.FileInfo) error {
	f, err := os.Open(hs.filePath)
	if err != nil {
		return errors.FileOperationError("Loading hash store", hs.filePath, "Cannot open change state", err)
	}
	defer func() { _ = f.Close() }()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return errors.FileOperationError("Loading hash store", hs.filePath, "Cannot verify change state file", err)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return errors.FileOperationError("Loading hash store", hs.filePath, "Cannot read change state", err)
	}
	// Decoder errors (notably timestamps) may quote sensitive input.
	invalid := errors.ConfigError("Loading hash store",
		"Invalid change state; restore a trusted backup or move the file aside before retrying", nil)
	var state HashStore
	if err := json.Unmarshal(data, &state); err != nil || state.Hashes == nil {
		return invalid
	}
	for path, entry := range state.Hashes {
		if path == "" || entry.Path != path || entry.Hash == "" {
			return invalid
		}
	}
	// Even an unchanged run must secure a readable legacy store.
	if current.Mode() != 0600 {
		if err := f.Chmod(0600); err != nil {
			return errors.FileOperationError("Securing hash store", hs.filePath, "Cannot restrict change state to its owner", err)
		}
	}
	hs.Hashes = state.Hashes
	return nil
}

func (hs *HashStore) save() error {
	data, err := json.MarshalIndent(hs, "", "  ")
	if err != nil {
		return errors.ConfigError("Serializing hash store", "Cannot encode change state", nil)
	}
	if err := replaceState(hs.filePath, data, os.Rename); err != nil {
		return errors.FileOperationError("Saving hash store", hs.filePath, "Cannot replace change state", err)
	}
	return nil
}

// replaceState publishes a complete private file without truncating the prior state.
func replaceState(path string, data []byte, rename func(string, string) error) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".opnix-state-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return rename(f.Name(), path)
}

// calculateHash calculates SHA-256 hash of a file's content
func (hs *HashStore) calculateHash(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", errors.FileOperationError(
			"Opening file for hashing",
			filePath,
			"Failed to open file for hash calculation",
			err,
		)
	}
	defer func() { _ = file.Close() }() // Ignore error - defer cleanup is best effort

	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", errors.FileOperationError(
			"Reading file for hashing",
			filePath,
			"Failed to read file content for hash calculation",
			err,
		)
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// HasChanged checks if a secret has changed since last deployment
func (hs *HashStore) hasChanged(filePath string) (bool, error) {
	// Calculate current hash
	currentHash, err := hs.calculateHash(filePath)
	if err != nil {
		return false, err
	}

	// Get file info for modification time
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return false, errors.FileOperationError(
			"Getting file info",
			filePath,
			"Failed to get file information",
			err,
		)
	}

	// Check if we have a previous hash
	previousHash, exists := hs.Hashes[filePath]
	if !exists {
		// First time seeing this file - it's "changed"
		hs.Hashes[filePath] = SecretHash{
			Path:         filePath,
			Hash:         currentHash,
			LastModified: fileInfo.ModTime(),
		}
		return true, nil
	}

	// Compare hashes
	if previousHash.Hash != currentHash {
		// Content changed - update stored hash
		hs.Hashes[filePath] = SecretHash{
			Path:         filePath,
			Hash:         currentHash,
			LastModified: fileInfo.ModTime(),
		}
		return true, nil
	}

	// No change detected
	return false, nil
}

// ExtractServiceActions extracts service actions from secret configuration
func (m *Manager) ExtractServiceActions(secret config.Secret, secretName string) ([]ServiceAction, error) {
	if secret.Services == nil {
		return nil, nil
	}

	var actions []ServiceAction

	switch services := secret.Services.(type) {
	case []interface{}:
		// Simple list of service names
		for _, svc := range services {
			if serviceName, ok := svc.(string); ok {
				actions = append(actions, ServiceAction{
					Name:    serviceName,
					Restart: m.config.RestartOnChange,
					After:   []string{"opnix-secrets.service"},
				})
			}
		}

	case map[string]interface{}:
		// Advanced service configuration
		for serviceName, svcConfig := range services {
			action := ServiceAction{
				Name:    serviceName,
				Restart: m.config.RestartOnChange,
				After:   []string{"opnix-secrets.service"},
			}

			// Parse service configuration
			if configMap, ok := svcConfig.(map[string]interface{}); ok {
				if restart, ok := configMap["restart"].(bool); ok {
					action.Restart = restart
				}
				if signal, ok := configMap["signal"].(string); ok {
					action.Signal = signal
				}
				if after, ok := configMap["after"].([]interface{}); ok {
					var afterServices []string
					for _, a := range after {
						if afterService, ok := a.(string); ok {
							afterServices = append(afterServices, afterService)
						}
					}
					action.After = afterServices
				}
			}

			actions = append(actions, action)
		}

	default:
		return nil, errors.ConfigError(
			fmt.Sprintf("Parsing services for secret %s", secretName),
			"Services field must be an array of strings or object with service configurations",
			nil,
		)
	}

	return actions, nil
}

// ProcessSecretChanges processes secrets and determines which services need restart
func (m *Manager) ProcessSecretChanges(secrets []config.Secret, secretPaths map[string]string) error {
	return m.ProcessOutputChanges(SecretOutputs(secrets, secretPaths))
}

// ProcessOutputChanges processes secret and template outputs together.
func (m *Manager) ProcessOutputChanges(outputs []Output) error {
	if !m.config.Enable {
		return nil
	}

	var changedSecrets []string
	var changedServiceActions []ServiceAction
	var configuredServiceActions []ServiceAction

	// Check each secret for changes
	for _, output := range outputs {
		secretName := output.Name

		actions, err := m.ExtractServiceActions(config.Secret{Services: output.Services}, secretName)
		if err != nil {
			if m.config.ErrorHandling.ContinueOnError {
				fmt.Fprintf(os.Stderr, "WARNING: Failed to extract service actions for %s: %v\n", secretName, err)
				continue
			}
			return err
		}
		configuredServiceActions = append(configuredServiceActions, actions...)

		// Get the actual file path for this secret
		secretPath := output.Path
		if secretPath == "" {
			continue
		}

		// Check if change detection is enabled
		hasChanged := true // Default to always changed if detection disabled
		if m.config.ChangeDetection.Enable && m.hashStore != nil {
			var err error
			hasChanged, err = m.hashStore.hasChanged(secretPath)
			if err != nil {
				if m.config.ErrorHandling.ContinueOnError {
					fmt.Fprintf(os.Stderr, "WARNING: Failed to check changes for %s: %v\n", secretName, err)
					continue
				}
				return err
			}
		}

		if hasChanged {
			changedSecrets = append(changedSecrets, secretName)
			changedServiceActions = append(changedServiceActions, actions...)
		}
	}

	// Save hash store if we have changes and change detection is enabled
	if len(changedSecrets) > 0 && m.config.ChangeDetection.Enable && m.hashStore != nil {
		if err := m.hashStore.save(); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: Failed to save hash store: %v\n", err)
		}
	}

	if len(changedServiceActions) > 0 {
		fmt.Printf("INFO: Processing %d changed secrets: %v\n", len(changedSecrets), changedSecrets)
	}

	recoveryActions, err := m.collectRecoveryActions(configuredServiceActions, changedServiceActions)
	if err != nil {
		return err
	}

	allServiceActions := append(changedServiceActions, recoveryActions...)
	if len(allServiceActions) > 0 {
		return m.processServiceActions(allServiceActions)
	}

	fmt.Printf("INFO: No secret changes detected, skipping service restarts\n")
	return nil
}

func (m *Manager) collectRecoveryActions(configuredActions, _ []ServiceAction) ([]ServiceAction, error) {
	var recoveryActions []ServiceAction
	for _, action := range configuredActions {
		recoverService, err := m.shouldRecoverService(action.Name)
		if err != nil {
			if m.config.ErrorHandling.ContinueOnError {
				fmt.Fprintf(os.Stderr, "WARNING: Failed to determine recovery state for %s: %v\n", action.Name, err)
				continue
			}
			return nil, err
		}
		if !recoverService {
			continue
		}

		recoveryAction := action
		recoveryAction.Start = true
		recoveryAction.Restart = false
		recoveryAction.Signal = ""
		recoveryActions = append(recoveryActions, recoveryAction)
	}

	if len(recoveryActions) > 0 {
		var serviceNames []string
		for _, action := range recoveryActions {
			serviceNames = append(serviceNames, action.Name)
		}
		fmt.Printf("INFO: Recovering %d services after successful secret processing: %v\n", len(recoveryActions), serviceNames)
	}

	return recoveryActions, nil
}

// processServiceActions executes the required service actions
func (m *Manager) processServiceActions(actions []ServiceAction) error {
	// Group actions by service to avoid duplicate operations
	serviceActions := make(map[string]ServiceAction)
	for _, action := range actions {
		// Start wins over restart/reload because try-restart is a no-op for inactive units.
		if existing, exists := serviceActions[action.Name]; exists {
			if existing.Start {
				continue
			}

			if action.Start {
				serviceActions[action.Name] = action
			} else if action.Restart && !existing.Restart {
				serviceActions[action.Name] = action
			}
		} else {
			serviceActions[action.Name] = action
		}
	}

	// Execute actions with retry logic
	var failures []string
	for serviceName, action := range serviceActions {
		if err := m.executeServiceAction(action); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", serviceName, err))

			if !m.config.ErrorHandling.ContinueOnError {
				return errors.ServiceError(
					fmt.Sprintf("Executing service action for %s", serviceName),
					serviceName,
					"start/restart/reload",
					err,
				)
			}
		}
	}

	if len(failures) > 0 {
		fmt.Fprintf(os.Stderr, "WARNING: Some service actions failed: %v\n", failures)
	}

	return nil
}

// executeServiceAction executes a single service action with retry logic
func (m *Manager) executeServiceAction(action ServiceAction) error {
	var args []string

	if action.Start {
		args = []string{"--no-block", "start", action.Name}
		fmt.Printf("INFO: Starting service %s\n", action.Name)
	} else if action.Signal != "" {
		args = []string{"kill", "--kill-whom=main", "--signal=" + action.Signal, "--", action.Name}
		fmt.Printf("INFO: Sending %s signal to service %s\n", action.Signal, action.Name)
	} else if action.Restart {
		// Restart service
		args = []string{"--no-block", "try-restart", action.Name}
		fmt.Printf("INFO: Restarting service %s\n", action.Name)
	} else {
		// Reload service
		args = []string{"--no-block", "reload", action.Name}
		fmt.Printf("INFO: Reloading service %s\n", action.Name)
	}

	// Positive maxRetries values count the initial attempt for compatibility.
	maxAttempts := max(1, m.config.ErrorHandling.MaxRetries)
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			fmt.Printf("INFO: Retrying service action for %s (attempt %d/%d)\n",
				action.Name, attempt+1, maxAttempts)
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		if m.dryRun {
			fmt.Printf("DRY-RUN: Would execute: %s %s\n", m.systemctl, strings.Join(args, " "))
			return nil
		}

		execCmd := exec.Command(m.systemctl, args...)
		output, err := execCmd.CombinedOutput()
		if err != nil {
			lastErr = fmt.Errorf("command failed: %v, output: %s", err, string(output))
			continue
		}

		// Success
		fmt.Printf("INFO: Successfully executed service action for %s\n", action.Name)
		return nil
	}

	return lastErr
}

// SetDryRun enables dry-run mode for testing
func (m *Manager) SetDryRun(dryRun bool) {
	m.dryRun = dryRun
}

// IsServiceRunning checks if a systemd service is currently running
func (m *Manager) IsServiceRunning(serviceName string) (bool, error) {
	status, err := m.getServiceStatus(serviceName)
	if err != nil {
		return false, err
	}

	return status.ActiveState == "active", nil
}

func (m *Manager) shouldRecoverService(serviceName string) (bool, error) {
	status, err := m.getServiceStatus(serviceName)
	if err != nil {
		return false, err
	}

	if status.ActiveState == "active" {
		return false, nil
	}

	if status.ActiveState == "failed" {
		return true, nil
	}

	return status.ActiveState == "inactive" && status.Result == "dependency", nil
}

func (m *Manager) getServiceStatus(serviceName string) (serviceStatus, error) {
	cmd := exec.Command(m.systemctl, "show", serviceName, "--property=ActiveState", "--property=SubState", "--property=Result")
	output, err := cmd.Output()
	if err != nil {
		return serviceStatus{}, errors.ServiceError(
			"Checking service status",
			serviceName,
			"show",
			err,
		)
	}

	status := serviceStatus{}
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}

		switch parts[0] {
		case "ActiveState":
			status.ActiveState = parts[1]
		case "SubState":
			status.SubState = parts[1]
		case "Result":
			status.Result = parts[1]
		}
	}

	if status.ActiveState == "" {
		return serviceStatus{}, errors.ServiceError(
			"Checking service status",
			serviceName,
			"show",
			fmt.Errorf("missing ActiveState in systemctl output"),
		)
	}

	return status, nil
}

// ValidateServices checks that all configured services exist and are valid
func (m *Manager) ValidateServices(services []string) error {
	for _, serviceName := range services {
		// Check if service unit exists
		cmd := exec.Command(m.systemctl, "cat", serviceName)
		if err := cmd.Run(); err != nil {
			return errors.ServiceError(
				"Validating service configuration",
				serviceName,
				"cat",
				fmt.Errorf("service unit not found or not accessible"),
			)
		}
	}

	return nil
}
