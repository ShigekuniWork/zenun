package bazel

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/bazelbuild/buildtools/build"
)

// File is an editable Starlark syntax tree and the snapshot it was parsed from.
// Edit AST in memory, then call [File.Save] to write the changes.
type File struct {
	Path     string
	original []byte
	AST      *build.File
}

// ReadFile resolves symlinks and reads a Starlark file with the supplied
// parser, such as [build.ParseBuild] or [build.ParseModule].
func ReadFile(path string, parse func(string, []byte) (*build.File, error)) (*File, error) {
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(realPath)
	if err != nil {
		return nil, err
	}
	tree, err := parse(realPath, data)
	if err != nil {
		return nil, err
	}
	return &File{Path: realPath, original: data, AST: tree}, nil
}

// ReadBuildFile reads the BUILD file in dir. It falls back to BUILD only
// when BUILD.bazel is missing.
func ReadBuildFile(dir string) (*File, error) {
	file, err := ReadFile(filepath.Join(dir, "BUILD.bazel"), build.ParseBuild)
	if errors.Is(err, os.ErrNotExist) {
		return ReadFile(filepath.Join(dir, "BUILD"), build.ParseBuild)
	}
	return file, err
}

// Save writes AST by atomically replacing the file, preserving its permissions.
// It returns an error if the file has changed since it was read.
func (f *File) Save() error {
	current, err := os.ReadFile(f.Path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, f.original) {
		return fmt.Errorf("%s changed while seph was running; retry the command", f.Path)
	}
	content := build.FormatWithoutRewriting(f.AST)
	if bytes.Equal(content, current) {
		return nil
	}
	info, err := os.Stat(f.Path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.Path), ".seph-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.Path)
}

// RemoveCalls removes the given top-level call nodes from the file.
func (f *File) RemoveCalls(calls ...*build.CallExpr) {
	remove := make(map[*build.CallExpr]bool, len(calls))
	for _, call := range calls {
		remove[call] = true
	}
	f.AST.Stmt = slices.DeleteFunc(f.AST.Stmt, func(stmt build.Expr) bool {
		call, ok := stmt.(*build.CallExpr)
		return ok && remove[call]
	})
}
