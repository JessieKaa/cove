package updater

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	maxExtractSingle = 1 << 30
	maxExtractTotal  = 2 << 30
	maxExtractFiles  = 50000
)

func hashStagedFile(name string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := os.Open(name)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxExtractSingle+1)); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

type extractBudget struct {
	count int
	bytes int64
}

func (b *extractBudget) add(size int64) error {
	b.count++
	if size < 0 || size > maxExtractSingle || b.count > maxExtractFiles || size > maxExtractTotal-b.bytes {
		return errors.New("archive extraction limit exceeded")
	}
	b.bytes += size
	return nil
}

// hasSymlinkComponent reports whether any element of path is a symbolic link.
// Unlike comparing filepath.EvalSymlinks output with the input, this does not
// reject legitimate paths whose canonical form differs only by Windows 8.3
// short names or macOS /private prefixes.
func hasSymlinkComponent(path string) bool {
	clean := filepath.Clean(path)
	volume := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean, volume)
	current := volume
	if strings.HasPrefix(rest, string(filepath.Separator)) {
		current += string(filepath.Separator)
		rest = strings.TrimPrefix(rest, string(filepath.Separator))
	}
	if current == "" {
		current = "."
	}
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		fi, err := os.Lstat(current)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// isPrivateDir reports whether a directory carries owner-only permissions.
// Windows has no POSIX permission bits (Go reports 0666/0777), so only the
// entry type is checked there.
func isPrivateDir(fi os.FileInfo) bool {
	if !fi.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || fi.Mode().Perm()&0077 == 0
}

func validateArchiveLocation(name string) error {
	abs, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	if hasSymlinkComponent(abs) {
		return errors.New("archive path contains a symlink or does not exist")
	}
	fi, err := os.Lstat(abs)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("archive is not a regular file")
	}
	dir, err := os.Lstat(filepath.Dir(abs))
	if err != nil || !isPrivateDir(dir) {
		return errors.New("archive directory is not private")
	}
	return nil
}
func secureMkdirAll(base, dest string) error {
	rel, err := filepath.Rel(base, dest)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("directory escapes stage")
	}
	current := base
	for _, p := range strings.Split(rel, string(filepath.Separator)) {
		if p == "." || p == "" {
			continue
		}
		current = filepath.Join(current, p)
		if err := os.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		fi, err := os.Lstat(current)
		if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return errors.New("unsafe extraction directory")
		}
	}
	return nil
}
func preflightZip(name string) error {
	z, err := zip.OpenReader(name)
	if err != nil {
		return err
	}
	defer z.Close()
	var budget extractBudget
	for _, f := range z.File {
		if _, err := safeJoin("/stage", f.Name); err != nil {
			return err
		}
		if f.UncompressedSize64 > maxExtractSingle {
			return errors.New("zip entry too large")
		}
		if err := budget.add(int64(f.UncompressedSize64)); err != nil {
			return err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			// Until archive-wide link resolution is implemented, fail closed: a
			// chain of individually safe links can still redirect ditto writes.
			return errors.New("zip symlinks are not yet supported by ditto preflight")
		} else if f.Mode()&os.ModeType != 0 && !f.FileInfo().IsDir() {
			return errors.New("unsupported zip entry type")
		}
	}
	return nil
}
func validateExtracted(root string) error {
	var b extractBudget
	compareRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		compareRoot = resolved
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		size := int64(0)
		if info.Mode().IsRegular() {
			size = info.Size()
		} else if info.Mode()&os.ModeSymlink != 0 {
			resolved, err := filepath.EvalSymlinks(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(compareRoot, resolved)
			if err != nil || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return errors.New("link escapes stage")
			}
		} else if !info.IsDir() {
			return errors.New("unsupported staged entry")
		}
		return b.add(size)
	})
}
func validateStaged(s *StagedUpdate) error {
	root, err := filepath.Abs(s.StageDir)
	if err != nil || s.StageDir == "" {
		return errors.New("invalid stage")
	}
	if hasSymlinkComponent(root) {
		return errors.New("invalid stage path")
	}
	fi, err := os.Lstat(root)
	if err != nil || !isPrivateDir(fi) {
		return errors.New("stage is not private")
	}
	// Compare against the canonical stage root so Windows short names do not
	// make staged entries look like they escape it.
	compareRoot := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		compareRoot = resolved
	}
	newPath, err := filepath.Abs(s.NewPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, newPath)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || hasSymlinkComponent(filepath.Dir(newPath)) {
		return errors.New("replacement outside stage")
	}
	resolved, err := filepath.EvalSymlinks(newPath)
	if err != nil {
		return err
	}
	rel, err = filepath.Rel(compareRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("replacement link escapes stage")
	}
	fi, err = os.Stat(newPath)
	if err != nil {
		return err
	}
	if (s.IsBundle && !fi.IsDir()) || (!s.IsBundle && !fi.Mode().IsRegular()) {
		return fmt.Errorf("invalid replacement type")
	}
	return validateExtracted(root)
}
