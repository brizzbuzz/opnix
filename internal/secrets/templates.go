package secrets

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/brizzbuzz/opnix/internal/config"
)

type preparedOutputs struct {
	secrets, templates []preparedOutput
}

type preparedOutput struct {
	name     string
	path     string // Configured path for results and managed symlinks.
	target   string // Resolved ordinary destination for publication.
	symlinks []string
	services interface{}
	content  []byte
	mode     os.FileMode
	uid, gid int
}

func metadata(owner, group, mode string) (os.FileMode, int, int, error) {
	if mode == "" {
		mode = "0600"
	}
	m, err := strconv.ParseUint(mode, 8, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("invalid output mode")
	}
	uid, gid := -1, -1
	if owner == "root" {
		uid = 0
	} else if owner != "" {
		u, err := user.Lookup(owner)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("unknown output owner %q", owner)
		}
		uid, err = strconv.Atoi(u.Uid)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("invalid owner ID")
		}
	}
	if group == "root" {
		gid = 0
	} else if group != "" {
		g, err := user.LookupGroup(group)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("unknown output group %q", group)
		}
		gid, err = strconv.Atoi(g.Gid)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("invalid group ID")
		}
	}
	return os.FileMode(m), uid, gid, nil
}

// canonicalDestination follows existing parent symlinks but not the final component.
func canonicalDestination(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(abs)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Join(resolved, filepath.Base(abs)), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		// Only missing directories can be created later. A dangling symlink
		// already occupies the path, even though EvalSymlinks returned ENOENT.
		if _, statErr := os.Lstat(parent); !os.IsNotExist(statErr) {
			return "", err
		}
		next := filepath.Dir(parent)
		if next == parent {
			return "", err
		}
		missing = append(missing, filepath.Base(parent))
		parent = next
	}
}

// destinationIndex records both output slots and directories needed by
// earlier outputs. Paths are clean and absolute, so only component boundaries
// can identify ancestors (for example, "app" is not an ancestor of "apple").
type destinationIndex struct {
	files   map[string]bool
	parents map[string]bool
}

func (idx destinationIndex) reserve(candidates []string) error {
	// Compare both spellings with prior outputs, not with each other.
	for _, path := range candidates {
		if idx.files[path] || idx.parents[path] {
			return fmt.Errorf("conflicting output paths")
		}
	}
	for _, path := range candidates {
		// A known directory already has all its ancestors indexed.
		for parent := filepath.Dir(path); !idx.parents[parent]; parent = filepath.Dir(parent) {
			if idx.files[parent] {
				return fmt.Errorf("conflicting output paths")
			}
			idx.parents[parent] = true
		}
	}
	for _, path := range candidates {
		idx.files[path] = true
	}
	return nil
}

// Resolve protected locations once per preflight, never across refreshes.
// Reserve the literal path, the resolved parent and any final symlink target.
func protectedPrefixes() []string {
	literal := []string{
		"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/boot", "/dev", "/proc", "/sys",
		"/etc/passwd", "/etc/shadow", "/etc/group",
	}
	prefixes := literal
	for _, prefix := range literal {
		parentResolved, err := canonicalDestination(prefix)
		if err == nil && parentResolved != prefix {
			prefixes = append(prefixes, parentResolved)
		}
		if target, err := filepath.EvalSymlinks(prefix); err == nil && target != prefix && target != parentResolved {
			prefixes = append(prefixes, target)
		}
	}
	return prefixes
}

func (p *Processor) prepare(cfg *config.Config) (*preparedOutputs, error) {
	result := &preparedOutputs{
		secrets:   make([]preparedOutput, len(cfg.Secrets)),
		templates: make([]preparedOutput, len(cfg.Templates)),
	}
	paths := destinationIndex{files: make(map[string]bool), parents: make(map[string]bool)}
	prefixes := protectedPrefixes()
	add := func(path string) error {
		if strings.Contains(path, "..") {
			return fmt.Errorf("unsafe output path")
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		canonical, err := canonicalDestination(abs)
		if err != nil {
			return err
		}
		candidates := []string{abs}
		if canonical != abs {
			candidates = append(candidates, canonical)
		}
		for _, candidate := range candidates {
			for _, prefix := range prefixes {
				if strings.HasPrefix(path, prefix) || strings.HasPrefix(candidate, prefix) {
					return fmt.Errorf("unsafe output path %q", candidate)
				}
			}
		}
		return paths.reserve(candidates)
	}
	for i, s := range cfg.Secrets {
		path, err := p.resolveSecretPathWithTemplate(s, fmt.Sprintf("secret[%d]", i))
		if err != nil {
			return nil, err
		}
		if err := add(path); err != nil {
			return nil, err
		}
		target, existing, err := ordinaryDestination(path)
		if err != nil {
			return nil, err
		}
		if target != path {
			// Reserve both the configured link and the file it updates.
			if err := add(target); err != nil {
				return nil, err
			}
		}
		mode, uid, gid, err := metadata(s.Owner, s.Group, s.Mode)
		if err != nil {
			return nil, err
		}
		// In-place writes retained any unspecified owner/group. Preserve
		// those IDs on the replacement inode, including through symlinks.
		if existing != nil {
			if uid == -1 {
				uid = int(existing.Uid)
			}
			if gid == -1 {
				gid = int(existing.Gid)
			}
		}
		for _, link := range s.Symlinks {
			if err := add(link); err != nil {
				return nil, err
			}
			// Managed links are replaced, not followed. Check anything else
			// occupying the slot before createSymlinks can remove it.
			info, err := os.Lstat(link)
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			if err == nil && info.Mode()&os.ModeSymlink == 0 {
				if _, err := checkOutputFile(link, info); err != nil {
					return nil, err
				}
			}
		}
		result.secrets[i] = preparedOutput{
			name: fmt.Sprintf("secret[%d]:%s", i, s.Path),
			path: path, target: target, mode: mode, uid: uid, gid: gid,
			symlinks: slices.Clone(s.Symlinks),
		}
	}
	for i, t := range cfg.Templates {
		path := p.resolveSecretPath(t.Path, t.Name)
		if err := add(path); err != nil {
			return nil, err
		}
		if err := checkDestination(path); err != nil {
			return nil, err
		}
		mode, uid, gid, err := metadata(t.Owner, t.Group, t.Mode)
		if err != nil {
			return nil, err
		}
		if mode&07000 != 0 {
			return nil, fmt.Errorf("template mode cannot contain special permission bits")
		}
		result.templates[i] = preparedOutput{
			name: t.Name, path: path, mode: mode, uid: uid, gid: gid,
			services: t.Services,
		}
	}
	return result, nil
}

// ordinaryDestination follows an existing final symlink, but never creates
// a missing target. Keep the configured path for service notifications.
func ordinaryDestination(path string) (string, *syscall.Stat_t, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return path, nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return "", nil, fmt.Errorf("cannot resolve secret destination symlink: %w", err)
		}
		info, err = os.Lstat(path)
		if err != nil {
			return "", nil, err
		}
	}
	stat, err := checkOutputFile(path, info)
	return path, stat, err
}

// checkDestination allows a missing file but never follows the final component.
func checkDestination(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = checkOutputFile(path, info)
	return err
}

func checkOutputFile(path string, info os.FileInfo) (*syscall.Stat_t, error) {
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("output destination is a symlink: %q", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("output destination is not a regular file: %q", path)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, fmt.Errorf("cannot inspect output link count: %q", path)
	}
	if stat.Nlink > 1 {
		return nil, fmt.Errorf("output has multiple hard links: %q; use symlinks instead", path)
	}
	return stat, nil
}
