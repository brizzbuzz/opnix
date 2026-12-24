package secrets

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// replaceOutput publishes one complete file. It does not sync to disk or
// roll back earlier outputs if a later publication fails.
func replaceOutput(output preparedOutput) error {
	// Rename the resolved file, never the configured symlink itself.
	if output.target != "" {
		output.path = output.target
	}
	dir := filepath.Dir(output.path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	stage, err := os.CreateTemp(dir, ".opnix-output-*")
	if err != nil {
		return err
	}
	return commitOutput(output, stage, os.Rename)
}

type stagedFile interface {
	io.WriteCloser
	Name() string
	Chown(int, int) error
	Chmod(os.FileMode) error
}

// commitOutput owns the stage. Rename is the only operation that changes
// the destination; it must come after every potentially failing file operation.
func commitOutput(output preparedOutput, stage stagedFile, rename func(string, string) error) (err error) {
	defer func() {
		if err != nil {
			if cleanupErr := os.Remove(stage.Name()); cleanupErr != nil && !os.IsNotExist(cleanupErr) {
				err = errors.Join(err, cleanupErr)
			}
		}
	}()
	writeErr := writeStage(output, stage)
	closeErr := stage.Close()
	if writeErr != nil || closeErr != nil {
		return errors.Join(writeErr, closeErr)
	}
	if err := checkDestination(output.path); err != nil {
		return err
	}
	return rename(stage.Name(), output.path)
}

func writeStage(output preparedOutput, stage stagedFile) error {
	n, err := stage.Write(output.content)
	if err != nil {
		return err
	}
	if n != len(output.content) {
		return io.ErrShortWrite
	}
	if output.uid != -1 || output.gid != -1 {
		if err := stage.Chown(output.uid, output.gid); err != nil {
			return err
		}
	}
	return stage.Chmod(output.mode)
}
