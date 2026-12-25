package status

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "scope")
	path := filepath.Join(dir, filename)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := Save(dir, now, Failed, nil); err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{dir: 0700, path: 0600} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != mode {
			t.Fatal("incorrect permissions")
		}
	}
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	if err := Save(dir, now, Complete, &zero); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || os.SameFile(old, info) {
		t.Fatal("expected replacement")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("unexpected history or staged file")
	}
	for _, kind := range []string{"symlink", "linked", "public", "public-dir", "directory-link", "unexpected", "invalid", "trailing"} {
		t.Run(kind, func(t *testing.T) {
			scope := filepath.Join(t.TempDir(), "scope")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			if kind == "directory-link" {
				must(os.Symlink(dir, scope))
			} else {
				must(os.Mkdir(scope, 0700))
				file := filepath.Join(scope, filename)
				switch kind {
				case "symlink":
					must(os.Symlink(path, file))
				case "linked":
					must(os.Link(path, file))
				case "public-dir":
					must(os.Chmod(scope, 0755))
				default:
					data, err := os.ReadFile(path)
					must(err)
					switch kind {
					case "unexpected":
						data = append([]byte(`{"private":true,`), data[1:]...)
					case "invalid":
						data = []byte(`{"version":1,"outcome":"private","lastAttempt":"2026-01-01T12:00:00Z"}`)
					case "trailing":
						data = append(data, '{', '}')
					}
					must(os.WriteFile(file, data, 0600))
					if kind == "public" {
						must(os.Chmod(file, 0644))
					}
				}
			}
			if _, err := Read(scope); err == nil {
				t.Fatal("unsafe state readable")
			}
			if err := Save(scope, now, Failed, nil); err == nil {
				t.Fatal("unsafe state replaced")
			}
		})
	}
}
