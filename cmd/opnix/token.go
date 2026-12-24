package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type tokenCommand struct {
	fs    *flag.FlagSet
	path  string
	input io.Reader
}

func newTokenCommand() *tokenCommand {
	tc := &tokenCommand{
		fs:    flag.NewFlagSet("token", flag.ExitOnError),
		input: os.Stdin,
	}

	tc.fs.Func("path", "Token file (default "+defaultTokenPath+")", func(path string) error {
		if tc.path != "" {
			return fmt.Errorf("specify -path only once")
		}
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("token path cannot be empty")
		}
		tc.path = path
		return nil
	})

	tc.fs.Usage = func() {
		fmt.Fprintf(tc.fs.Output(), "Usage: opnix token set [-path FILE] or opnix token [-path FILE] set\n")
		tc.fs.PrintDefaults()
	}

	return tc
}

func (t *tokenCommand) Name() string { return t.fs.Name() }

func (t *tokenCommand) Init(args []string) error {
	// The flag package stops at the first positional argument.
	setFirst := len(args) > 0 && args[0] == "set"
	if setFirst {
		args = args[1:]
	}
	if err := t.fs.Parse(args); err != nil {
		return err
	}
	if !setFirst && t.fs.Arg(0) != "set" {
		t.fs.Usage()
		return fmt.Errorf("expected token subcommand set")
	}
	if (setFirst && t.fs.NArg() != 0) || t.fs.NArg() > 1 {
		return fmt.Errorf("unexpected arguments after token set")
	}
	if t.path == "" {
		t.path = defaultTokenPath
	}
	return nil
}

func (t *tokenCommand) Run() error {
	dir := filepath.Dir(t.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("cannot create token directory: %w", err)
	}
	if info, err := os.Lstat(t.path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("token destination must be a regular file, not a symlink or special file")
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("cannot inspect token destination: %w", err)
	}

	// Stage privately beside the destination so a failed write leaves it intact.
	f, err := os.CreateTemp(dir, ".opnix-token-*")
	if err != nil {
		return fmt.Errorf("cannot create temporary token file: %w", err)
	}
	installed := false
	defer func() {
		if !installed {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()

	fmt.Fprintf(t.fs.Output(), "Please paste your 1Password service account token (press Enter when done):\n")
	token, err := bufio.NewReader(t.input).ReadString('\n')
	if err != nil {
		return fmt.Errorf("error reading input: %w", err)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("token cannot be empty")
	}

	if _, err := f.WriteString(token); err != nil {
		return fmt.Errorf("failed to write token file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to close token file: %w", err)
	}
	if err := os.Rename(f.Name(), t.path); err != nil {
		return fmt.Errorf("failed to install token file: %w", err)
	}
	installed = true
	fmt.Fprintf(t.fs.Output(), "Token successfully stored at %s\n", t.path)
	return nil
}
