package secrets

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// writeOutput reconciles readable, identical files in place. Changed or
// unreadable outputs use per-file atomic replacement.
func writeOutput(output preparedOutput) error {
	if output.target != "" {
		output.path = output.target
	}
	info, err := os.Lstat(output.path)
	if os.IsNotExist(err) {
		return replaceOutput(output)
	}
	if err != nil {
		return err
	}
	stat, err := checkOutputFile(output.path, info)
	if err != nil {
		return err
	}
	if info.Size() != int64(len(output.content)) {
		return replaceOutput(output)
	}
	same, err := sameContent(output.path, output.content)
	if err != nil && !os.IsPermission(err) {
		return err
	}
	if !same {
		return replaceOutput(output)
	}

	uid, gid := output.uid, output.gid
	if uid == int(stat.Uid) {
		uid = -1
	}
	if gid == int(stat.Gid) {
		gid = -1
	}
	changeOwner := uid != -1 || gid != -1
	if changeOwner {
		if err := os.Chown(output.path, uid, gid); err != nil {
			return err
		}
	}
	// Chown can clear permission bits; restore the declared mode afterward.
	const permissionBits = os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
	if changeOwner || info.Mode()&permissionBits != output.mode&permissionBits {
		return os.Chmod(output.path, output.mode)
	}
	return nil
}

// sameContent compares a size-matched file without buffering a second copy
// of a potentially large attachment.
func sameContent(path string, content []byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, min(len(content), 32*1024))
	for len(content) > 0 {
		chunk := buf[:min(len(buf), len(content))]
		if _, err := io.ReadFull(f, chunk); err != nil {
			return false, err
		}
		if !bytes.Equal(chunk, content[:len(chunk)]) {
			return false, nil
		}
		content = content[len(chunk):]
	}
	return true, nil
}

// replaceOutput publishes one complete file. It does not sync to disk or
// roll back earlier outputs if a later publication fails.
func replaceOutput(output preparedOutput) error {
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
