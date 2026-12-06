package typescript

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"zenun/sephirot/internal/bazel"
)

const (
	manifestFile  = "package.json"
	lockFile      = "pnpm-lock.yaml"
	workspaceFile = "pnpm-workspace.yaml"
)

var packageName = regexp.MustCompile(`^(?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

type registry struct {
	dir      string
	manifest []byte
	lock     []byte
	pins     map[string]string
}

func readRegistry(w *bazel.Workspace) (*registry, error) {
	return readRegistryDir(filepath.Join(w.Root(), registryPackage))
}

func readRegistryDir(dir string) (*registry, error) {
	manifest, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		return nil, err
	}
	var fields struct {
		Dependencies map[string]string
	}
	if err := json.Unmarshal(manifest, &fields); err != nil {
		return nil, fmt.Errorf("read npm registry: %w", err)
	}
	for name, version := range fields.Dependencies {
		if !packageName.MatchString(name) || !exactVersion(version) {
			return nil, fmt.Errorf("expected an exact npm pin, got %s@%s", name, version)
		}
	}
	lock, err := os.ReadFile(filepath.Join(dir, lockFile))
	if err != nil {
		return nil, err
	}
	return &registry{dir: dir, manifest: manifest, lock: lock, pins: fields.Dependencies}, nil
}

type registryEdit struct {
	before *registry
	*registry
}

func (r *registry) pnpm(ctx context.Context, w *bazel.Workspace, command string, args ...string) (registryEdit, error) {
	staging, err := os.MkdirTemp("", "seph-pnpm-")
	if err != nil {
		return registryEdit{}, err
	}
	defer os.RemoveAll(staging)
	settings, err := os.ReadFile(filepath.Join(r.dir, workspaceFile))
	if err != nil {
		return registryEdit{}, err
	}
	for name, content := range map[string][]byte{
		manifestFile: r.manifest, lockFile: r.lock, workspaceFile: settings,
	} {
		if err := os.WriteFile(filepath.Join(staging, name), content, 0600); err != nil {
			return registryEdit{}, err
		}
	}
	pnpmArgs := []string{"run", "--noshow_progress", "@pnpm//:pnpm", "--", "--dir", staging, command, "--config.lockfile-only=true", "--config.ignore-scripts=true"}
	if _, err := w.Run(ctx, nil, append(pnpmArgs, args...)...); err != nil {
		return registryEdit{}, err
	}
	next, err := readRegistryDir(staging)
	return registryEdit{before: r, registry: next}, err
}

func (edit registryEdit) save() error {
	current, err := readRegistryDir(edit.before.dir)
	if err != nil {
		return err
	}
	if !bytes.Equal(current.manifest, edit.before.manifest) || !bytes.Equal(current.lock, edit.before.lock) {
		return fmt.Errorf("the npm registry changed while seph was running; retry the command")
	}
	if bytes.Equal(current.manifest, edit.manifest) && bytes.Equal(current.lock, edit.lock) {
		return nil
	}
	staging, err := os.MkdirTemp(current.dir, ".seph-save-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	backup := filepath.Join(staging, "manifest.previous")
	manifest := filepath.Join(current.dir, manifestFile)
	lock := filepath.Join(current.dir, lockFile)
	for _, file := range []struct {
		destination string
		staged      string
		content     []byte
	}{
		{manifest, backup, current.manifest},
		{manifest, filepath.Join(staging, manifestFile), edit.manifest},
		{lock, filepath.Join(staging, lockFile), edit.lock},
	} {
		info, err := os.Stat(file.destination)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file.staged, file.content, info.Mode().Perm()); err != nil {
			return err
		}
	}
	if err := os.Rename(filepath.Join(staging, manifestFile), manifest); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(staging, lockFile), lock); err != nil {
		return errors.Join(err, os.Rename(backup, manifest))
	}
	return nil
}
