package secrets

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestOrdinaryOutputFollowsParentAndFinalLinks(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.Mkdir(realDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(realDir, "target")
	if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias", "output")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}

	const ref = "op://Example/Service/password"
	client := &mockClient{secrets: map[string]string{ref: "new"}}
	cfg := &config.Config{Secrets: []config.Secret{{Reference: ref, Path: "alias/output"}}}
	result, err := NewProcessor(client, dir).Process(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if result.SecretPaths["secret[0]:alias/output"] != link {
		t.Fatal("expected the configured path for service notifications")
	}
	if got, err := os.Readlink(link); err != nil || got != "target" {
		t.Fatalf("final link changed: %q, %v", got, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "new" {
		t.Fatalf("target not updated: %v", err)
	}
}

func TestPreflightPathBoundaries(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(".", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		first, second string
		conflict      bool
	}{
		{"app", "app/config/key", true},
		{"app", "alias/app", true},
		{"app", "alias/app/config/key", true},
		{"app", "apple/config", false},
		{"app/config", "alias/app/config.json", false},
		{"app/config", "app/key", false},
	} {
		for _, pair := range [][2]string{{tc.first, tc.second}, {tc.second, tc.first}} {
			cfg := &config.Config{Secrets: []config.Secret{{Path: pair[0]}, {Path: pair[1]}}}
			_, err := NewProcessor(nil, dir).prepare(cfg)
			if (err != nil) != tc.conflict || (err != nil && err.Error() != "conflicting output paths") {
				t.Errorf("paths %q: conflict=%t, got %v", pair, tc.conflict, err)
			}
		}
	}
}

func TestPreflightRejectsUnsafeDestinations(t *testing.T) {
	for _, kind := range []string{"field", "file", "template", "managed link"} {
		fixtures := []string{"hard link", "directory", "fifo"}
		if kind != "managed link" {
			fixtures = append(fixtures, "linked hard link", "linked fifo")
		}
		for _, fixture := range fixtures {
			t.Run(kind+"/"+fixture, func(t *testing.T) {
				dir := t.TempDir()
				first := filepath.Join(dir, "first")
				target := filepath.Join(dir, "target")
				if err := os.WriteFile(first, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				switch fixture {
				case "hard link", "linked hard link":
					err = os.Link(first, target)
				case "directory":
					err = os.Mkdir(target, 0700)
				case "fifo", "linked fifo":
					err = syscall.Mkfifo(target, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				path := target
				if fixture == "linked hard link" || fixture == "linked fifo" {
					path = filepath.Join(dir, "alias")
					if err := os.Symlink("target", path); err != nil {
						t.Fatal(err)
					}
				}
				before, err := os.Lstat(path)
				if err != nil {
					t.Fatal(err)
				}
				const ref = "op://Example/Service/password"
				// No fixtures: even on regression retrieval fails before opening a FIFO.
				client := &mockClient{resolveCalls: map[string]int{}}
				cfg := &config.Config{Secrets: []config.Secret{{Reference: ref, Path: "earlier"}}}
				switch kind {
				case "field":
					cfg.Secrets = append(cfg.Secrets, config.Secret{Reference: ref, Path: path})
				case "file":
					cfg.Secrets = append(cfg.Secrets, config.Secret{Kind: config.SecretKindFile, Reference: "op://Example/Service/archive.bin", Path: path})
				case "managed link":
					cfg.Secrets[0].Symlinks = []string{path}
				case "template":
					cfg.Templates = []config.Template{{Name: "app", Path: path, Content: "new"}}
				}
				if err := cfg.Validate(); err != nil {
					t.Fatal(err)
				}
				if _, err := NewProcessor(client, dir).Process(cfg); err == nil || len(client.resolveCalls) != 0 {
					t.Fatal("expected destination rejection before retrieval")
				}
				if _, err := os.Lstat(filepath.Join(dir, "earlier")); !os.IsNotExist(err) {
					t.Fatal("earlier output created")
				}
				if after, err := os.Lstat(path); err != nil || !os.SameFile(before, after) {
					t.Fatal("destination replaced")
				}
				if data, err := os.ReadFile(first); err != nil || string(data) != "keep" {
					t.Fatal("unrelated file changed")
				}
			})
		}
	}
}

func TestDestinationRejectionPreservesLinksAndFiles(t *testing.T) {
	for _, scenario := range []string{"dangling", "template link", "target alias", "ancestor", "link replaces parent"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range []string{"first", "target"} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			target := "target"
			if scenario == "dangling" {
				target = "missing"
			}
			link := filepath.Join(dir, "link")
			if scenario == "link replaces parent" {
				target = "."
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(link)
			if err != nil {
				t.Fatal(err)
			}

			const ref = "op://Example/Service/password"
			client := &mockClient{resolveCalls: map[string]int{}}
			cfg := &config.Config{Secrets: []config.Secret{{Reference: ref, Path: "first"}}}
			switch scenario {
			case "dangling":
				cfg.Secrets = append(cfg.Secrets, config.Secret{Reference: ref, Path: "link"})
			case "template link":
				cfg.Templates = []config.Template{{Name: "app", Path: "link", Content: "new"}}
			case "target alias":
				cfg.Secrets = append(cfg.Secrets, config.Secret{Reference: ref, Path: "link"}, config.Secret{Reference: ref, Path: "target"})
			case "link replaces parent":
				cfg.Secrets[0].Symlinks = []string{link}
				cfg.Secrets = append(cfg.Secrets, config.Secret{Reference: ref, Path: "link/child"})
			case "ancestor":
				cfg.Secrets = append(cfg.Secrets, config.Secret{Reference: ref, Path: "nested/child"}, config.Secret{Reference: ref, Path: "nested"})
			}
			if _, err := NewProcessor(client, dir).Process(cfg); err == nil || len(client.resolveCalls) != 0 {
				t.Fatal("expected rejection before retrieval")
			}
			if after, err := os.Lstat(link); err != nil || !os.SameFile(before, after) {
				t.Fatal("existing symlink changed")
			}
			for _, file := range []string{"first", "target"} {
				if data, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(data) != "old" {
					t.Fatalf("%s changed: %v", file, err)
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
				t.Fatal("unexpected output created")
			}
		})
	}
}
