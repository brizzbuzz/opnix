package main

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenSetArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom token")
	for _, args := range [][]string{
		{"set", "--path", path},
		{"set", "-path", path},
		{"-path", path, "set"},
		{"set", "--path=" + path},
	} {
		cmd := newTokenCommand()
		if err := cmd.Init(args); err != nil || cmd.path != path {
			t.Errorf("Init(%q): path = %q, err = %v", args, cmd.path, err)
		}
	}
	cmd := newTokenCommand()
	if err := cmd.Init([]string{"set"}); err != nil || cmd.path != defaultTokenPath {
		t.Errorf("unexpected default path %q: %v", cmd.path, err)
	}
}

func TestTokenHelpShowsCanonicalUsage(t *testing.T) {
	cmd := newTokenCommand()
	var help strings.Builder
	cmd.fs.SetOutput(&help)
	cmd.fs.Usage()
	if !strings.HasPrefix(help.String(), "Usage: opnix token set [--path FILE]\n") || strings.Contains(help.String(), " -path") {
		t.Errorf("unexpected token help: %s", help.String())
	}
}

func TestTokenRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{}, {"unknown"}, {"set", "extra"}, {"set", "-unknown"}, {"set", "-path"},
		{"set", "--path", "a", "--path", "b"},
		{"set", "-path="}, {"-path", "a", "set", "-path", "b"},
		{"set", "-path", "a", "-path", "b"}, {"-path", "a", "-path", "b", "set"},
	} {
		cmd := newTokenCommand()
		cmd.fs.Init("token", flag.ContinueOnError)
		cmd.fs.SetOutput(io.Discard)
		if err := cmd.Init(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestTokenSetReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	cmd := newTokenCommand()
	if err := cmd.Init([]string{"set", "--path", path}); err != nil || cmd.path != path {
		t.Fatal("wrong token destination")
	}
	cmd.input = strings.NewReader("synthetic-marker\n")
	var diagnostics strings.Builder
	cmd.fs.SetOutput(&diagnostics)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || after.Mode().Perm() != 0600 {
		t.Errorf("expected private replacement, got mode %o", after.Mode().Perm())
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "synthetic-marker" {
		t.Fatal("unexpected token file contents")
	}
	if diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), "synthetic-marker") {
		t.Error("expected token-free diagnostics")
	}
}

func TestTokenSetFailurePreservesExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := newTokenCommand()
	if err := cmd.Init([]string{"set", "-path", path}); err != nil || cmd.path != path {
		t.Fatal("wrong token destination")
	}
	var diagnostics strings.Builder
	cmd.fs.SetOutput(&diagnostics)
	cmd.input = strings.NewReader("partial-marker") // EOF before the terminating newline.
	err := cmd.Run()
	if err == nil || strings.Contains(err.Error()+diagnostics.String(), "partial-marker") {
		t.Fatal("expected a token-free read error")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
		t.Fatal("failed replacement changed prior token")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("failed replacement left temporary files")
	}
}

func TestTokenSetRejectsSymlinkBeforePrompt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "link")
	if err := os.Symlink(filepath.Join(dir, "target"), path); err != nil {
		t.Fatal(err)
	}
	cmd := newTokenCommand()
	cmd.path = path
	var diagnostics strings.Builder
	cmd.fs.SetOutput(&diagnostics)
	cmd.input = strings.NewReader("synthetic-marker\n")
	if err := cmd.Run(); err == nil || diagnostics.Len() != 0 {
		t.Fatal("expected symlink rejection before prompting")
	}
	if _, err := os.Readlink(path); err != nil {
		t.Fatal("token symlink was replaced")
	}
	if _, err := os.Stat(filepath.Join(dir, "target")); !os.IsNotExist(err) {
		t.Fatal("token symlink was followed")
	}
}
