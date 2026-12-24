package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestRefreshRetentionAndRetry(t *testing.T) {
	const (
		fieldRef = "op://Example/Service/password"
		fileRef  = "op://Example/Service/archive.bin"
		oldFile  = "\x00\xffold"
		newFile  = "\x00\xffnew"
	)
	for _, failure := range []string{"missing source", "render", "late write"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			client := &mockClient{
				secrets: map[string]string{fieldRef: "old"},
				files:   map[string][]byte{fileRef: []byte(oldFile)},
			}
			p := NewProcessor(client, dir)
			cfg := &config.Config{
				Secrets: []config.Secret{
					{Name: "password", Reference: fieldRef, Path: "field"},
					{Kind: config.SecretKindFile, Reference: fileRef, Path: "files/archive"},
					{Reference: fieldRef, Path: "retired", Symlinks: []string{filepath.Join(dir, "legacy")}},
				},
				Templates: []config.Template{
					{Name: "app", Path: "app", Content: "password=" + config.Placeholder("password")},
				},
			}
			check := func(path, want string) {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(dir, path))
				if err != nil || string(data) != want {
					t.Fatalf("unexpected output at %s: %v", path, err)
				}
			}
			if _, err := p.Process(cfg); err != nil {
				t.Fatal(err)
			}
			check("field", "old")
			check("files/archive", oldFile)
			check("app", "password=old")
			check("retired", "old")
			check("legacy", "old")

			// Remove one declaration and introduce a never-published template.
			cfg.Secrets = cfg.Secrets[:2]
			added := config.Template{Name: "added", Path: "added", Content: config.Placeholder("password")}
			cfg.Templates = append(cfg.Templates, added)
			client.secrets[fieldRef] = "new"
			client.files[fileRef] = []byte(newFile)
			fileDir := filepath.Join(dir, "files")
			switch failure {
			case "missing source":
				delete(client.files, fileRef)
			case "render":
				cfg.Templates[1].Content = config.Placeholder("missing")
			case "late write":
				if os.Geteuid() == 0 {
					t.Skip("root can create staged files in a read-only directory")
				}
				// Allow inspection but prevent staging the second replacement.
				if err := os.Chmod(fileDir, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(fileDir, 0700) })
			}

			result, err := p.Process(cfg)
			if err == nil || result != nil {
				t.Fatal("failed refresh must not report success")
			}
			if failure == "late write" {
				if !errors.Is(err, os.ErrPermission) {
					t.Fatalf("expected staging permission failure: %v", err)
				}
				check("field", "new") // No batch rollback.
			} else {
				check("field", "old")
			}
			check("files/archive", oldFile)
			check("app", "password=old")
			check("retired", "old")
			check("legacy", "old")
			if _, err := os.Lstat(filepath.Join(dir, "added")); !os.IsNotExist(err) {
				t.Fatal("new template should still be absent")
			}

			client.files[fileRef] = []byte(newFile)
			cfg.Templates[1] = added
			if failure == "late write" {
				if err := os.Chmod(fileDir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := p.Process(cfg); err != nil {
				t.Fatal(err)
			}
			check("field", "new")
			check("files/archive", newFile)
			check("app", "password=new")
			check("added", "new")
			check("retired", "old") // A successful retry does not prune retired paths.
			check("legacy", "old")
		})
	}
}
