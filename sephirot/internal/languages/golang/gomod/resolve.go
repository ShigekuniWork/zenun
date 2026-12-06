// Package gomod resolves Go module graphs using a temporary module and
// checks the result against Bazel's existing version selections.
package gomod

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// Pin is a recorded module version, checksum, and direct dependency status.
type Pin struct {
	Version  string
	Sum      string
	Indirect bool
}

// Module holds Go tool metadata for a selected module. Main and Error let
// [Resolve] discard the temporary root module and detect failed lookups.
type Module struct {
	Path    string
	Version string
	Sum     string
	Main    bool
	Error   json.RawMessage
}

// Resolve returns the selected version of path and its resulting module
// graph in module path order. Use "latest" for wanted to query the Go tool.
// Existing pins are preserved, and inherited versions from Bazel act as
// lower bounds. The caller supplies a Go command that honors -C.
func Resolve(goCommand func(...string) ([]byte, error), existing map[string]Pin, inherited map[string]string, path, wanted string) (string, []Module, error) {
	return resolve(goCommand, existing, inherited, path, wanted, false)
}

// Update resolves a new version of an existing pin. It allows necessary
// indirect upgrades and preserves every other direct pin.
func Update(goCommand func(...string) ([]byte, error), existing map[string]Pin, inherited map[string]string, path, wanted string) (string, []Module, error) {
	return resolve(goCommand, existing, inherited, path, wanted, true)
}

func resolve(goCommand func(...string) ([]byte, error), existing map[string]Pin, inherited map[string]string, path, wanted string, updating bool) (string, []Module, error) {
	dir, run, err := scratch(goCommand, existing)
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)

	output, err := run("list", "-m", "-json", path+"@"+wanted)
	if err != nil {
		return "", nil, err
	}
	var requested Module
	if err := json.Unmarshal(output, &requested); err != nil {
		return "", nil, fmt.Errorf("read requested module: %w", err)
	}
	if requested.Path != path {
		return "", nil, fmt.Errorf("requested module %s resolved to %s", path, requested.Path)
	}
	if err := module.Check(path, requested.Version); err != nil {
		return "", nil, err
	}
	if wanted != "latest" && wanted != requested.Version {
		return "", nil, VersionConflict(path, wanted, requested.Version)
	}
	if current, ok := existing[path]; updating && ok && semver.Compare(requested.Version, current.Version) < 0 {
		return "", nil, fmt.Errorf("cannot downgrade %s from %s to %s", path, current.Version, requested.Version)
	}

	roots := directRoots(existing)
	roots[path] = requested.Version
	graph, err := resolveGraph(run, roots, existing, inherited, path, requested.Version, updating)
	if err != nil {
		return "", nil, err
	}
	if err := fetchSums(run, graph, existing); err != nil {
		return "", nil, err
	}
	return requested.Version, graph, nil
}

// Reachable returns the module graph of the direct pins and any extra roots.
// Exclude removes one direct root from the calculation while retaining its
// version floor if it is still reached transitively.
func Reachable(goCommand func(...string) ([]byte, error), existing map[string]Pin, inherited map[string]string, extraRoots []string, exclude string) ([]Module, error) {
	roots := directRoots(existing)
	for _, path := range extraRoots {
		roots[path] = existing[path].Version
	}
	delete(roots, exclude)
	if len(roots) == 0 {
		return nil, nil
	}
	dir, run, err := scratch(goCommand, existing)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	return resolveGraph(run, roots, existing, inherited, "", "", false)
}

func directRoots(existing map[string]Pin) map[string]string {
	roots := make(map[string]string)
	for path, pin := range existing {
		if !pin.Indirect {
			roots[path] = pin.Version
		}
	}
	return roots
}

func scratch(goCommand func(...string) ([]byte, error), existing map[string]Pin) (string, func(...string) ([]byte, error), error) {
	dir, err := os.MkdirTemp("", "seph-go-*")
	if err != nil {
		return "", nil, err
	}
	run := func(args ...string) ([]byte, error) {
		return goCommand(append([]string{"-C", dir}, args...)...)
	}
	if _, err := run("mod", "init", "seph.invalid/resolver"); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	var sumFile strings.Builder
	for _, path := range slices.Sorted(maps.Keys(existing)) {
		pin := existing[path]
		if strings.HasPrefix(pin.Sum, "h1:") {
			fmt.Fprintf(&sumFile, "%s %s %s\n", path, pin.Version, pin.Sum)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), []byte(sumFile.String()), 0600); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	return dir, run, nil
}

func resolveGraph(run func(...string) ([]byte, error), roots map[string]string, existing map[string]Pin, inherited map[string]string, path, version string, updating bool) ([]Module, error) {
	requirements := roots
	for len(requirements) != 0 {
		args := []string{"mod", "edit"}
		for _, path := range slices.Sorted(maps.Keys(requirements)) {
			args = append(args, "-require="+path+"@"+requirements[path])
		}
		if _, err := run(args...); err != nil {
			return nil, err
		}
		output, err := run("list", "-mod=mod", "-m", "-json", "all")
		if err != nil {
			return nil, err
		}
		graph, err := decodeModules(output)
		if err != nil {
			return nil, err
		}
		requirements = make(map[string]string)
		for _, item := range graph {
			required, err := constrainedVersion(item, existing, inherited, path, version, updating)
			if err != nil {
				return nil, err
			}
			if required != item.Version {
				requirements[item.Path] = required
			}
		}
		if len(requirements) == 0 {
			slices.SortFunc(graph, func(a, b Module) int { return strings.Compare(a.Path, b.Path) })
			return graph, nil
		}
		// Resolve again at the higher versions, which may introduce more dependencies.
	}
	return nil, nil
}

func constrainedVersion(selected Module, existing map[string]Pin, inherited map[string]string, path, version string, updating bool) (string, error) {
	required := selected.Version
	if bazelVersion := inherited[selected.Path]; semver.Compare(bazelVersion, required) > 0 {
		if selected.Path == path {
			return "", fmt.Errorf("Bazel already selects %s@%s. Requested %s", path, bazelVersion, version)
		}
		required = bazelVersion
	}
	if current, ok := existing[selected.Path]; ok && !(updating && selected.Path == path) {
		if semver.Compare(required, current.Version) > 0 && !(updating && current.Indirect) {
			return "", VersionConflict(selected.Path, current.Version, required)
		}
		if semver.Compare(required, current.Version) < 0 {
			required = current.Version
		}
	}
	if selected.Path == path && version != required {
		return "", VersionConflict(path, version, required)
	}
	return required, nil
}

func fetchSums(run func(...string) ([]byte, error), graph []Module, existing map[string]Pin) error {
	args := []string{"mod", "download", "-json"}
	for i, item := range graph {
		if pin, ok := existing[item.Path]; ok && pin.Version == item.Version && strings.HasPrefix(pin.Sum, "h1:") {
			graph[i].Sum = pin.Sum
			continue
		}
		graph[i].Sum = ""
		args = append(args, item.Path+"@"+item.Version)
	}
	if len(args) == 3 {
		return nil
	}
	output, err := run(args...)
	if err != nil {
		return err
	}
	downloaded, err := decodeModules(output)
	if err != nil {
		return err
	}
	sums := make(map[string]string, len(downloaded))
	for _, item := range downloaded {
		sums[item.Path+"@"+item.Version] = item.Sum
	}
	for i, item := range graph {
		if item.Sum == "" {
			sum := sums[item.Path+"@"+item.Version]
			if !strings.HasPrefix(sum, "h1:") {
				return fmt.Errorf("missing checksum for %s@%s", item.Path, item.Version)
			}
			graph[i].Sum = sum
		}
	}
	return nil
}

func decodeModules(output []byte) ([]Module, error) {
	decoder := json.NewDecoder(bytes.NewReader(output))
	var mods []Module
	for {
		var item Module
		if err := decoder.Decode(&item); err != nil {
			if err == io.EOF {
				return mods, nil
			}
			return nil, fmt.Errorf("read Go module metadata: %w", err)
		}
		if len(item.Error) > 0 && string(item.Error) != "null" {
			return nil, fmt.Errorf("read module %s: %s", item.Path, item.Error)
		}
		if item.Main || item.Path == "go" || item.Path == "toolchain" {
			continue
		}
		if err := module.Check(item.Path, item.Version); err != nil {
			return nil, err
		}
		mods = append(mods, item)
	}
}

// VersionConflict reports which pinned module would need to change version.
func VersionConflict(path, pinned, required string) error {
	return fmt.Errorf("%s is pinned at %s, but this addition requires %s", path, pinned, required)
}
