package secrets

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestRepeatedOrdinaryPublication(t *testing.T) {
	const ref = "op://Example/Service/credential"
	for _, kind := range []config.SecretKind{config.SecretKindField, config.SecretKindFile} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "data")
			link := filepath.Join(t.TempDir(), "alias")
			content := []byte("synthetic value")
			if kind == config.SecretKindFile {
				content = bytes.Repeat([]byte{0, 0xff, 0x80}, 22000)
			}
			client := &mockClient{secrets: map[string]string{ref: string(content)}, files: map[string][]byte{ref: content}}
			p := NewProcessor(client, dir)
			cfg := &config.Config{Secrets: []config.Secret{{Kind: kind, Reference: ref, Path: "data", Mode: "0640", Symlinks: []string{link}}}}
			run := func() os.FileInfo {
				t.Helper()
				if _, err := p.Process(cfg); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(link); err != nil || !bytes.Equal(data, content) {
					t.Fatalf("wrong bytes through managed link: %v", err)
				}
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0640 {
					t.Fatal("expected declared mode")
				}
				return info
			}
			run()
			past := time.Unix(1234567890, 0)
			for _, name := range []string{path, filepath.Dir(link)} {
				if err := os.Chtimes(name, past, past); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, drift := range []bool{false, true} {
				if drift {
					if err := os.Chmod(path, 0600); err != nil {
						t.Fatal(err)
					}
				}
				after := run()
				if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
					t.Errorf("identical content rewritten (mode drift: %v)", drift)
				}
				if info, err := os.Stat(filepath.Dir(link)); err != nil || !info.ModTime().Equal(past) {
					t.Error("correct managed symlink recreated")
				}
			}
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			if after := run(); !os.SameFile(before, after) {
				t.Fatal("repairing a missing link replaced the file")
			}

			// A same-size rotation differing only in the last byte must still publish.
			content[len(content)-1] ^= 1
			client.secrets[ref] = string(content)
			if after := run(); os.SameFile(before, after) {
				t.Fatal("changed content did not use atomic replacement")
			}
		})
	}
}

func TestUnchangedOutputRepairsGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data")
	content := []byte("fixture")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, err := checkOutputFile(path, before)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, gid := range groups {
		if gid == int(stat.Gid) {
			continue
		}
		if err := os.Chown(path, -1, gid); err != nil {
			continue
		}
		output := preparedOutput{path: path, content: content, mode: 0600, uid: -1, gid: int(stat.Gid)}
		if err := writeOutput(output); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		updated, err := checkOutputFile(path, after)
		if err != nil || updated.Gid != stat.Gid || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			t.Fatal("group was not repaired in place")
		}
		return
	}
	t.Skip("no alternate group available for ownership drift")
}

func TestOrdinaryPublicationUnreadable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	if err := os.WriteFile(path, []byte("old"), 0000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("filesystem permits reading despite mode 0000")
	} else if !os.IsPermission(err) {
		t.Fatal(err)
	}
	const ref = "op://Example/Service/credential"
	cfg := &config.Config{Secrets: []config.Secret{{Path: "data", Reference: ref}}}
	client := &mockClient{secrets: map[string]string{ref: "new"}}
	if _, err := NewProcessor(client, dir).Process(cfg); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("unreadable file was not replaced: %v", err)
	}
}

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
