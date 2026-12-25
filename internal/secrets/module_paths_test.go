package secrets

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

// TestModuleSecretPaths consumes the module fixtures from nix/checks/paths.nix.
func TestModuleSecretPaths(t *testing.T) {
	path := os.Getenv("OPNIX_PATH_FIXTURE")
	if path == "" {
		t.Skip("requires evaluated module fixture")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		config.Config
		Expected map[string]string
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Expected) == 0 || len(fixture.Expected) != len(fixture.Secrets) {
		t.Fatal("missing secret accessors")
	}
	client := &mockClient{secrets: map[string]string{}, files: map[string][]byte{}}
	// Distinguish files even when multiple declarations share a reference.
	for i := range fixture.Secrets {
		secret := &fixture.Secrets[i]
		secret.Reference = "op://Example/Service/" + secret.Name
		client.secrets[secret.Reference] = secret.Reference
		client.files[secret.Reference] = []byte(secret.Reference)
	}
	if _, err := NewProcessor(client, os.Getenv("OPNIX_PATH_ROOT")).Process(&fixture.Config); err != nil {
		t.Fatal(err)
	}
	for _, secret := range fixture.Secrets {
		dest := fixture.Expected[secret.Name]
		got, err := os.ReadFile(dest)
		if err != nil || string(got) != secret.Reference {
			t.Errorf("%s: no matching output at %q: %v", secret.Name, dest, err)
		}
	}
}
