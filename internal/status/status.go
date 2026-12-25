// Package status stores one private, non-identifying refresh snapshot per scope.
package status

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const filename = "refresh.json"

// Outcome describes the last completed invocation, not consumer health.
type Outcome string

const (
	Never    Outcome = "never"
	Complete Outcome = "complete"
	Partial  Outcome = "partial"
	Failed   Outcome = "failed"
	Skipped  Outcome = "skipped"
)

// Record contains only aggregate information. Nil means unknown.
type Record struct {
	Version     int        `json:"version"`
	LastAttempt *time.Time `json:"lastAttempt"`
	LastSuccess *time.Time `json:"lastSuccess"`
	Outcome     Outcome    `json:"outcome"`
	Pending     *int       `json:"pending"`
}

var errInvalid = errors.New("invalid or unsafe status record")

func (r Record) valid() bool {
	if r.Version != 1 || r.LastAttempt == nil || r.LastAttempt.IsZero() ||
		(r.LastSuccess != nil && (r.LastSuccess.IsZero() || r.LastSuccess.After(*r.LastAttempt))) ||
		(r.Pending != nil && *r.Pending < 0) {
		return false
	}
	switch r.Outcome {
	case Complete:
		return r.LastSuccess != nil && r.LastSuccess.Equal(*r.LastAttempt) && r.Pending != nil && *r.Pending == 0
	case Partial:
		return r.Pending != nil
	case Skipped:
		return r.Pending == nil
	case Failed:
		return true
	}
	return false
}

func private(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0077 == 0 && (info.IsDir() || stat.Nlink == 1)
}

// Read never creates the directory, repairs permissions or follows a final link.
func Read(dir string) (Record, error) {
	empty := Record{Version: 1, Outcome: Never}
	info, err := os.Lstat(filepath.Clean(dir))
	if os.IsNotExist(err) {
		return empty, nil
	}
	if err != nil || !info.IsDir() || !private(info) {
		return Record{}, errInvalid
	}
	path := filepath.Join(dir, filename)
	info, err = os.Lstat(path)
	if os.IsNotExist(err) {
		return empty, nil
	}
	if err != nil || !info.Mode().IsRegular() || !private(info) {
		return Record{}, errInvalid
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Record{}, errInvalid
	}
	defer func() { _ = f.Close() }()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return Record{}, errInvalid
	}
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return Record{}, errInvalid
	}
	var record Record
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&record) != nil || decoder.Decode(&struct{}{}) != io.EOF || !record.valid() {
		return Record{}, errInvalid
	}
	return record, nil
}

// Save replaces a valid snapshot only after a complete private write.
func Save(dir string, now time.Time, outcome Outcome, pending *int) error {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	record, err := Read(dir)
	if err != nil {
		return err
	}
	now = now.UTC()
	record.LastAttempt, record.Outcome, record.Pending = &now, outcome, pending
	if outcome == Complete {
		record.LastSuccess = &now
	}
	if !record.valid() {
		return errInvalid
	}
	f, err := os.CreateTemp(dir, ".refresh-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(record)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, filename))
}
