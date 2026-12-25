package main

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"syscall"
	"time"
)

// The same user can reach overlapping outputs through different configs,
// output roots and state paths. Coordinate before any provider work.
func refreshLockPath() (string, error) {
	if os.Geteuid() == 0 {
		return "/var/run/opnix-refresh.lock", nil
	}
	u, err := user.Current()
	if err != nil || !filepath.IsAbs(u.HomeDir) {
		return "", errors.New("cannot determine refresh lock directory")
	}
	dir := filepath.Join(u.HomeDir, ".local", "state", "opnix")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return filepath.Join(dir, "refresh.lock"), nil
}

// Close releases the advisory lock. Never unlink it: waiters may still have
// the old inode open, allowing another writer to lock a different inode.
func acquireRefreshLock(ctx context.Context, path string) (*os.File, error) {
	if path == "" {
		var err error
		path, err = refreshLockPath()
		if err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		_ = f.Close()
		return nil, errors.New("unsafe refresh lock")
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != os.Geteuid() || stat.Nlink != 1 {
		_ = f.Close()
		return nil, errors.New("unsafe refresh lock")
	}
	for ctx.Err() == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = f.Close()
	return nil, ctx.Err()
}
