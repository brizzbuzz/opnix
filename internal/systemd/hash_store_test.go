package systemd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const legacyState = `{"hashes":{"example":{"path":"example","hash":"legacy-marker","lastModified":"2024-01-02T03:04:05Z"}}}`

func TestHashStoreLegacyPermissionsAndReplacement(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte(legacyState), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	store, err := NewHashStore(path)
	if err != nil || store.Hashes["example"].Hash != "legacy-marker" {
		t.Fatal("could not reload legacy state")
	}
	before, err := os.Stat(path)
	if err != nil || before.Mode().Perm() != 0600 {
		t.Error("legacy state not private on load")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != legacyState {
		t.Fatal("load rewrote legacy state")
	}
	store.Hashes["next"] = SecretHash{Path: "next", Hash: "new-marker"}
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || after.Mode().Perm() != 0600 || os.SameFile(before, after) {
		t.Error("expected a private replacement")
	}
	reloaded, err := NewHashStore(path)
	if err != nil || reloaded.Hashes["next"].Hash != "new-marker" || reloaded.Hashes["example"].Hash != "legacy-marker" {
		t.Fatal("replacement lost state")
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0750 {
		t.Fatal("changed existing parent permissions")
	}
}

func TestHashStoreFailedReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte(legacyState), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	err = replaceState(path, []byte(`{"hashes":{}}`), func(from, to string) error {
		if filepath.Dir(from) != dir || to != path {
			t.Fatal("state not staged beside its destination")
		}
		if info, err := os.Stat(from); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("staged state not private")
		}
		return os.ErrPermission
	})
	if err != os.ErrPermission {
		t.Fatalf("expected rename failure, got %v", err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Fatal("failed replacement changed prior file or mode")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != legacyState {
		t.Fatal("failed replacement changed prior contents")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("failed replacement left a temporary file")
	}
}

func TestHashStoreLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state")
	link := filepath.Join(dir, "link")
	if err := os.Symlink("state", link); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHashStore(link); err == nil {
		t.Fatal("dangling state link treated as a new store")
	}
	if err := os.WriteFile(path, []byte(legacyState), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewHashStore(link)
	if err != nil {
		t.Fatal(err)
	}
	store.Hashes["next"] = SecretHash{Path: "next", Hash: "new-marker"}
	if err := store.save(); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(link); err != nil || target != "state" {
		t.Fatal("state symlink was replaced")
	}
	reloaded, err := NewHashStore(path)
	if err != nil || len(reloaded.Hashes) != 2 {
		t.Fatal("state target was not updated")
	}
	if err := os.Link(path, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHashStore(link); err == nil {
		t.Fatal("accepted state with multiple hard links")
	}
}

func TestHashStoreRejectsMalformedState(t *testing.T) {
	for name, data := range map[string]string{
		"truncated":  `{"hashes":`,
		"null":       `null`,
		"missing":    `{}`,
		"null map":   `{"hashes":null}`,
		"null entry": `{"hashes":{"example":null}}`,
		"bad time":   `{"hashes":{"example":{"path":"example","hash":"marker","lastModified":"private-marker"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			store, err := NewHashStore(path)
			if err == nil || store != nil {
				t.Fatal("malformed state accepted")
			}
			if strings.Contains(err.Error(), "marker") {
				t.Error("error disclosed state contents")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != data {
				t.Fatal("malformed state overwritten")
			}
		})
	}
}
