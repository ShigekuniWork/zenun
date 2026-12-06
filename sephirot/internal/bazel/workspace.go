// Package bazel finds the active workspace and edits its BUILD and Bzlmod files.
// It also runs Bazel commands against that workspace.
package bazel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Workspace identifies a Bazel module root and the directory where seph was invoked.
type Workspace struct {
	root string
	dir  string
}

// Open finds the nearest ancestor containing MODULE.bazel. When invoked by
// bazel run, it starts at BUILD_WORKING_DIRECTORY if set.
func Open() (*Workspace, error) {
	dir := os.Getenv("BUILD_WORKING_DIRECTORY")
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	for root := dir; ; root = filepath.Dir(root) {
		if _, err := os.Stat(filepath.Join(root, "MODULE.bazel")); err == nil {
			return &Workspace{root: root, dir: dir}, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if filepath.Dir(root) == root {
			return nil, fmt.Errorf("no MODULE.bazel found above %s", dir)
		}
	}
}

// Lock acquires exclusive access for seph edits to the workspace. The caller
// must close the returned file to release the lock. The context bounds the wait.
func (w *Workspace) Lock(ctx context.Context) (*os.File, error) {
	// Lock the directory inode so replacing a Bazel file does not release the lock.
	dir, err := os.Open(w.root)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			dir.Close()
			return nil, fmt.Errorf("lock workspace: %w", err)
		}
		select {
		case <-ctx.Done():
			dir.Close()
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Run executes Bazel from the workspace root and returns its standard output.
// The first argument in args is the Bazel subcommand. Entries in env override
// inherited environment variables. An error includes output from the failed command.
func (w *Workspace) Run(ctx context.Context, env []string, args ...string) ([]byte, error) {
	binary, err := exec.LookPath(os.Getenv("BAZEL"))
	if err != nil {
		binary, err = exec.LookPath("bazel")
	}
	if err != nil {
		binary, err = exec.LookPath("bazelisk")
		if err != nil {
			return nil, errors.New("cannot find bazel or bazelisk on PATH")
		}
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = w.root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		if message := strings.TrimSpace(string(output)); message != "" {
			detail = strings.TrimSpace(detail + "\n" + message)
		}
		return nil, fmt.Errorf("bazel %s: %w\n%s", args[0], err, detail)
	}
	return output, nil
}

// Root returns the absolute directory containing MODULE.bazel.
func (w *Workspace) Root() string { return w.root }

// Dir returns the absolute directory from which seph was invoked.
func (w *Workspace) Dir() string { return w.dir }

// Package returns the Bazel package path of the invocation directory.
func (w *Workspace) Package() string {
	path, _ := filepath.Rel(w.root, w.dir)
	if path == "." {
		return ""
	}
	return filepath.ToSlash(path)
}
