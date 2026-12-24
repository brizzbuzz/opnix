package secrets

import (
	stderrors "errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/errors"
	"github.com/brizzbuzz/opnix/internal/validation"
)

type SecretClient interface {
	ResolveSecrets(references []string) (map[string]string, error)
	ResolveFiles(references []string) (map[string][]byte, error)
}

type ProcessResult struct {
	SecretPaths    map[string]string // Maps secret names to their file paths
	ProcessedCount int
	Templates      []TemplateResult
}

type TemplateResult struct {
	Name     string
	Path     string
	Services interface{}
}

type Processor struct {
	client       SecretClient
	outputDir    string
	pathTemplate string
	defaults     map[string]string
}

func NewProcessor(client SecretClient, outputDir string) *Processor {
	return &Processor{
		client:    client,
		outputDir: outputDir,
	}
}

func NewProcessorWithConfig(client SecretClient, outputDir, pathTemplate string, defaults map[string]string) *Processor {
	return &Processor{
		client:       client,
		outputDir:    outputDir,
		pathTemplate: pathTemplate,
		defaults:     defaults,
	}
}

// Process uses a per-run copy so configuration overrides cannot leak into later runs.
func (p Processor) Process(cfg *config.Config) (*ProcessResult, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is nil")
	}
	// Validate exactly the settings used for preparation and publication.
	effective := *cfg
	if effective.PathTemplate == "" {
		effective.PathTemplate = p.pathTemplate
	}
	if len(effective.Defaults) == 0 {
		effective.Defaults = p.defaults
	}
	cfg = &effective
	p.pathTemplate, p.defaults = cfg.PathTemplate, cfg.Defaults
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	prepared, err := p.prepare(cfg)
	if err != nil {
		return nil, err
	}

	fieldReferences, fileReferences := uniqueReferencesByKind(cfg.Secrets)
	resolvedSecrets := make(map[string]string, len(fieldReferences))
	if len(fieldReferences) > 0 {
		var err error
		resolvedSecrets, err = p.client.ResolveSecrets(fieldReferences)
		if err != nil {
			if len(cfg.Templates) > 0 {
				return nil, redactedResolutionError{"failed to resolve template sources", errors.ExitCode(err)}
			}
			return nil, wrapResolutionError(err)
		}
	}
	resolvedFiles := make(map[string][]byte, len(fileReferences))
	if len(fileReferences) > 0 {
		var err error
		resolvedFiles, err = p.client.ResolveFiles(fileReferences)
		if err != nil {
			if len(cfg.Templates) > 0 {
				return nil, redactedResolutionError{"failed to resolve secret sources", errors.ExitCode(err)}
			}
			return nil, wrapResolutionError(err)
		}
	}
	values := make(map[string]string)
	for i, secret := range cfg.Secrets {
		if secret.Kind == config.SecretKindFile {
			data, ok := resolvedFiles[secret.Reference]
			if !ok {
				return nil, fmt.Errorf("missing resolved file source")
			}
			prepared.secrets[i].content = data
		} else {
			value, ok := resolvedSecrets[secret.Reference]
			if !ok {
				return nil, fmt.Errorf("missing resolved field source")
			}
			prepared.secrets[i].content = []byte(value)
			if secret.Name != "" {
				values[secret.Name] = value
			}
		}
	}
	for i, template := range cfg.Templates {
		content, err := config.RenderTemplate(template.Content, values)
		if err != nil {
			return nil, fmt.Errorf("rendering template %q: %w", template.Name, err)
		}
		prepared.templates[i].content = []byte(content)
	}
	return p.publish(prepared)
}

func (p *Processor) publish(prepared *preparedOutputs) (*ProcessResult, error) {
	result := &ProcessResult{SecretPaths: make(map[string]string, len(prepared.secrets))}
	if err := os.MkdirAll(p.outputDir, 0755); err != nil {
		return nil, errors.FileOperationError(
			"Creating output directory",
			p.outputDir,
			"Failed to create output directory",
			err,
		)
	}

	for _, output := range prepared.secrets {
		if err := writeSecret(output); err != nil {
			return nil, errors.WrapWithSuggestions(
				err,
				fmt.Sprintf("Processing %s", output.name),
				"secret processing",
				[]string{
					"Check the secret configuration for errors",
					"Verify 1Password reference is correct",
					"Ensure target directory permissions are correct",
				},
			)
		}

		result.SecretPaths[output.name] = output.path
		result.ProcessedCount++
	}
	for _, output := range prepared.templates {
		if err := writeTemplate(output); err != nil {
			return nil, fmt.Errorf("writing template %q: %w", output.name, err)
		}
		result.Templates = append(result.Templates, TemplateResult{Name: output.name, Path: output.path, Services: output.services})
	}

	return result, nil
}

func writeSecret(output preparedOutput) error {
	parentDir := filepath.Dir(output.path)
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		return errors.FileOperationError(
			fmt.Sprintf("Creating parent directory for %s", output.name),
			parentDir, "Failed to create parent directory", err,
		)
	}
	if err := os.WriteFile(output.path, output.content, output.mode); err != nil {
		return errors.FileOperationError(
			fmt.Sprintf("Writing secret file for %s", output.name),
			output.path, "Failed to write secret to file", err,
		)
	}
	if output.uid != -1 || output.gid != -1 {
		if err := os.Chown(output.path, output.uid, output.gid); err != nil {
			return errors.FileOperationError(
				fmt.Sprintf("Setting ownership for %s", output.name),
				output.path, "Failed to change ownership", err,
			)
		}
	}
	// WriteFile preserves permissions for existing files.
	if err := os.Chmod(output.path, output.mode); err != nil {
		return errors.FileOperationError(
			fmt.Sprintf("Setting permissions for %s", output.name),
			output.path, fmt.Sprintf("Failed to change permissions to %04o", output.mode), err,
		)
	}
	return createSymlinks(output.path, output.symlinks, output.name)
}

func uniqueReferencesByKind(secrets []config.Secret) ([]string, []string) {
	seenFields := make(map[string]struct{}, len(secrets))
	seenFiles := make(map[string]struct{}, len(secrets))
	var fields, files []string
	for _, secret := range secrets {
		if secret.Kind == config.SecretKindFile {
			if _, ok := seenFiles[secret.Reference]; ok {
				continue
			}
			seenFiles[secret.Reference] = struct{}{}
			files = append(files, secret.Reference)
			continue
		}
		if _, ok := seenFields[secret.Reference]; ok {
			continue
		}
		seenFields[secret.Reference] = struct{}{}
		fields = append(fields, secret.Reference)
	}
	return fields, files
}

// Keep the exit status without retaining provider details in the error chain.
type redactedResolutionError struct {
	message string
	code    int
}

func (e redactedResolutionError) Error() string { return e.message }
func (e redactedResolutionError) ExitCode() int { return e.code }

func wrapResolutionError(err error) error {
	suggestions := []string{
		"Check the failed 1Password references listed above",
		"Create any missing vaults, items, fields, or files before restarting opnix-secrets.service",
		"If rate-limited, wait for the 1Password reset window before retrying",
	}
	var resolutionErr *errors.ProviderResolutionError
	if stderrors.As(err, &resolutionErr) {
		for _, failure := range resolutionErr.Failures {
			if failure.Kind == errors.ProviderErrorMissingReference {
				suggestions = append(suggestions,
					"If this service belongs to an older NixOS generation, restore any retired 1Password references until its rollback window closes",
				)
				break
			}
		}
	}
	return errors.WrapWithSuggestions(
		err,
		"Resolving 1Password references",
		"secret processing",
		suggestions,
	)
}

// resolveSecretPath resolves the final path for a secret based on custom path logic (legacy)
func (p *Processor) resolveSecretPath(secretPath, secretName string) string {
	// If path is absolute, use it directly (custom path management)
	if filepath.IsAbs(secretPath) {
		return secretPath
	}

	// For relative paths, combine with outputDir (backward compatibility)
	return filepath.Join(p.outputDir, secretPath)
}

// resolveSecretPathWithTemplate resolves the final path for a secret with template support
func (p *Processor) resolveSecretPathWithTemplate(secret config.Secret, secretName string) (string, error) {
	path, err := validation.ResolvePath(secret.Path, p.pathTemplate, secret.Variables, p.defaults, secretName)
	if err != nil {
		return "", err
	}
	return p.resolveSecretPath(path, secretName), nil
}

// createSymlinks creates symlinks for a secret file
func createSymlinks(targetPath string, symlinks []string, secretName string) error {
	for i, symlinkPath := range symlinks {
		symlinkName := fmt.Sprintf("%s.symlinks[%d]", secretName, i)

		// Create parent directory for symlink if needed
		parentDir := filepath.Dir(symlinkPath)
		if err := os.MkdirAll(parentDir, 0755); err != nil {
			return errors.FileOperationError(
				fmt.Sprintf("Creating parent directory for symlink %s", symlinkName),
				parentDir,
				"Failed to create parent directory for symlink",
				err,
			)
		}

		// Remove existing symlink or file if it exists
		if err := os.Remove(symlinkPath); err != nil && !os.IsNotExist(err) {
			return errors.FileOperationError(
				fmt.Sprintf("Removing existing symlink %s", symlinkName),
				symlinkPath,
				"Failed to remove existing symlink or file",
				err,
			)
		}

		// Create the symlink
		if err := os.Symlink(targetPath, symlinkPath); err != nil {
			return errors.FileOperationError(
				fmt.Sprintf("Creating symlink %s", symlinkName),
				symlinkPath,
				fmt.Sprintf("Failed to create symlink to %s", targetPath),
				err,
			)
		}
	}

	return nil
}
