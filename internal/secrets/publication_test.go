package secrets

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

// failingStage uses a real temporary file so the tests also exercise cleanup.
type failingStage struct {
	*os.File
	fail string
	err  error
}

func (s failingStage) Write(p []byte) (int, error) {
	if s.fail == "short write" {
		return s.File.Write(p[:1])
	}
	if s.fail == "write" {
		n, err := s.File.Write(p[:1])
		if err != nil {
			return n, err
		}
		return n, s.err
	}
	return s.File.Write(p)
}

func (s failingStage) Chown(uid, gid int) error {
	if s.fail == "chown" {
		return s.err
	}
	return s.File.Chown(uid, gid)
}

func (s failingStage) Chmod(mode os.FileMode) error {
	if s.fail == "chmod" {
		return s.err
	}
	return s.File.Chmod(mode)
}

func (s failingStage) Close() error {
	err := s.File.Close()
	if s.fail == "close" {
		return s.err
	}
	return err
}

func TestReplacementFailurePreservesDestination(t *testing.T) {
	for _, fail := range []string{"write", "short write", "chown", "chmod", "close", "rename"} {
		t.Run(fail, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "secret")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			file, err := os.CreateTemp(dir, ".stage-*")
			if err != nil {
				t.Fatal(err)
			}
			want := errors.New("injected " + fail + " failure")
			if fail == "short write" {
				want = io.ErrShortWrite
			}
			stage := failingStage{File: file, fail: fail, err: want}
			output := preparedOutput{path: path, content: []byte("replacement"), mode: 0640, uid: os.Geteuid(), gid: -1}
			err = commitOutput(output, stage, func(from, to string) error {
				if fail != "rename" || from != file.Name() || to != path {
					t.Fatal("unexpected rename")
				}
				if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
					t.Fatal("stage not closed before rename")
				}
				if info, err := os.Stat(from); err != nil || info.Mode().Perm() != output.mode {
					t.Fatal("stage mode not applied before rename")
				}
				return want
			})
			if !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
				t.Fatal("destination identity or permissions changed")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
				t.Fatal("destination content changed")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatal("stage was not removed")
			}
		})
	}
}

func TestOrdinaryPublicationKeepsOldReaders(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind config.SecretKind
		want string
	}{
		{"field", config.SecretKindField, "rotated\n"},
		{"file", config.SecretKindFile, "\x00\xff\n\x80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "data")
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			path := target
			if tc.kind == config.SecretKindFile {
				path = filepath.Join(t.TempDir(), "link")
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			reader, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()

			const ref = "op://Example/Service/credential"
			client := &mockClient{secrets: map[string]string{ref: tc.want}, files: map[string][]byte{ref: []byte(tc.want)}}
			cfg := &config.Config{Secrets: []config.Secret{{Path: path, Reference: ref, Kind: tc.kind, Mode: "0640"}}}
			p := NewProcessor(client, dir)
			plan, err := p.prepare(cfg)
			if err != nil {
				t.Fatal(err)
			}
			output := plan.secrets[0]
			if output.uid == -1 || output.gid == -1 {
				t.Fatal("unspecified ownership must be inherited from the existing file")
			}
			if _, err := p.Process(cfg); err != nil {
				t.Fatal(err)
			}
			if old, err := io.ReadAll(reader); err != nil || string(old) != "old" {
				t.Fatalf("open reader lost prior version: %v", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != tc.want {
				t.Fatalf("new reader did not see exact replacement: %v", err)
			}
			if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0640 {
				t.Fatal("replacement mode not applied to target")
			}
			if path != target {
				if got, err := os.Readlink(path); err != nil || got != target {
					t.Fatal("destination link changed")
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatal("unexpected staging files")
			}
		})
	}
}
