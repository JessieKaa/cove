// Package workspace contains explicitly authorized worktree operations.
package workspace

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cove/internal/process"
)

type SetupScript struct {
	RepoPath, WorktreePath, RelPath, AbsPath, Preview string
	digest                                            [sha256.Size]byte
}

// InspectSetupScript finds the first supported script. Symlinks are resolved and
// must remain within the worktree. Preview reads at most 16 KiB and 20 lines.
func InspectSetupScript(repoRoot, worktreePath string) (*SetupScript, error) {
	root, err := filepath.Abs(worktreePath)
	if err != nil || worktreePath == "" {
		return nil, fmt.Errorf("invalid worktree path")
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	for _, rel := range []string{".cove/setup.sh", ".orca/setup.sh", "setup.sh"} {
		path := filepath.Join(root, rel)
		_, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		within, err := filepath.Rel(root, resolved)
		if err != nil || !filepath.IsLocal(within) {
			return nil, fmt.Errorf("setup script escapes worktree")
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("setup script is not a regular file")
		}
		f, err := os.Open(resolved)
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(io.LimitReader(f, 16<<10))
		var lines []string
		for len(lines) < 20 && scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		err = scanner.Err()
		f.Close()
		if err != nil {
			return nil, err
		}
		if info.Size() > 16<<20 {
			return nil, fmt.Errorf("setup script too large")
		}
		content, err := os.ReadFile(resolved)
		if err != nil {
			return nil, err
		}
		return &SetupScript{RepoPath: repoRoot, WorktreePath: root, RelPath: rel, AbsPath: resolved, Preview: strings.Join(lines, "\n"), digest: sha256.Sum256(content)}, nil
	}
	return nil, os.ErrNotExist
}

// RunSetupScript revalidates the selected path immediately before execution.
// Output is unredacted: callers must sanitize it before displaying or logging it.
func RunSetupScript(ctx context.Context, script SetupScript) (string, error) {
	current, err := InspectSetupScript(script.RepoPath, script.WorktreePath)
	if err != nil {
		return "", err
	}
	if current.RelPath != script.RelPath || current.AbsPath != script.AbsPath || current.WorktreePath != script.WorktreePath || current.Preview != script.Preview || current.digest != script.digest {
		return "", fmt.Errorf("setup script changed since inspection")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd, err := process.ShellScript(ctx, current.AbsPath)
	if err != nil {
		return "", err
	}
	cmd.Dir = current.WorktreePath
	if err := configureSetupProcess(cmd); err != nil {
		return "", err
	}
	var output setupOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	err = cmd.Run()
	return output.String(), err
}
