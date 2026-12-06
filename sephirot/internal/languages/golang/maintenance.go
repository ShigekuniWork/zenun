package golang

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"golang.org/x/mod/module"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
	"zenun/sephirot/internal/languages/golang/gomod"
)

// List returns the explicit module tags in the Go registry.
func (Backend) List(w *bazel.Workspace) ([]dependency.Registration, error) {
	reg, err := readRegistry(w)
	if err != nil {
		return nil, err
	}
	entries := make([]dependency.Registration, 0, len(reg.pins))
	for path, pin := range reg.pins {
		entries = append(entries, dependency.Registration{Reference: path, Version: pin.Version, Indirect: pin.Indirect})
	}
	return entries, nil
}

// MatchDependency selects labels from the canonical repositories of an exact module
// path, including any repository brought into scope under an alternate name.
func (Backend) MatchDependency(w *bazel.Workspace, mapping bazel.RepoMapping, path string) (func(string) bool, error) {
	reg, err := readRegistry(w)
	if err != nil {
		return nil, err
	}
	if _, exists := reg.pins[path]; !exists {
		return nil, nil
	}
	repos := reg.repos(mapping, path)
	return func(label string) bool { return slices.Contains(repos, bazel.LabelRepo(label)) }, nil
}

// Update upgrades a registered Go module and any indirect pins it requires.
// An omitted version resolves to latest. Other direct pins remain fixed.
func (Backend) Update(ctx context.Context, w *bazel.Workspace, reference string) (string, error) {
	path, wanted, err := moduleReference(reference)
	if err != nil {
		return "", err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return "", err
	}
	if _, exists := reg.pins[path]; !exists {
		return "", fmt.Errorf("%s is not registered; first run seph go add %s", path, path)
	}
	inherited, err := bazelGoVersions(ctx, w, reg.extension)
	if err != nil {
		return "", err
	}
	version, graph, err := gomod.Update(sdkCommand(ctx, w), reg.modulePins(), inherited, path, wanted)
	if err != nil {
		return "", err
	}
	if err := reg.applyGraph(path, graph); err != nil {
		return "", err
	}
	return path + "@" + version, reg.file.Save()
}

// PlanDelete removes a module pin or demotes a direct pin to indirect when
// another registered module still requires it. Its use_repo entries are removed.
func (Backend) PlanDelete(ctx context.Context, w *bazel.Workspace, path string) (dependency.Edit, error) {
	if err := module.CheckPath(path); err != nil {
		return dependency.Edit{}, err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return dependency.Edit{}, err
	}
	pin, exists := reg.pins[path]
	if !exists {
		return dependency.Edit{}, fmt.Errorf("%s is not registered", path)
	}
	// Keep the dependency closure of modules with explicit repository overrides.
	var extraRoots []string
	for candidate := range reg.pins {
		if len(reg.overrideCalls(candidate)) != 0 {
			extraRoots = append(extraRoots, candidate)
		}
	}
	keep, err := retainedModules(ctx, w, reg, extraRoots, path)
	if err != nil {
		return dependency.Edit{}, err
	}
	return reg.planDelete(path, pin, keep)
}

func (r *registry) planDelete(path string, pin pin, keep map[string]bool) (dependency.Edit, error) {
	if keep[path] && pin.Indirect {
		return dependency.Edit{}, fmt.Errorf("cannot delete %s; required by another registered Go module", path)
	}
	r.extension.UnimportRepo(r.repoName(path))
	reference := path + "@" + pin.Version
	if keep[path] {
		setTagAttr(pin.call, "indirect", bazel.Ident("True"))
		return dependency.Edit{Results: []string{"kept as indirect " + reference}, Save: r.file.Save}, nil
	}
	r.file.RemoveCalls(append(r.overrideCalls(path), pin.call)...)
	return dependency.Edit{Results: []string{"deleted " + reference}, Save: r.file.Save}, nil
}

// PlanTidy drops unreachable indirect module tags. Explicit registrations,
// imported repositories, and modules with repository overrides are roots.
func (Backend) PlanTidy(ctx context.Context, w *bazel.Workspace, used map[string]bool) (dependency.Edit, error) {
	reg, err := readRegistry(w)
	if err != nil {
		return dependency.Edit{}, err
	}
	mapping, err := w.RepositoryMapping(ctx)
	if err != nil {
		return dependency.Edit{}, err
	}
	var extraRoots []string
	for path, pin := range reg.pins {
		if pin.Indirect && reg.indirectRoot(mapping, used, path) {
			extraRoots = append(extraRoots, path)
		}
	}
	keep, err := retainedModules(ctx, w, reg, extraRoots, "")
	if err != nil {
		return dependency.Edit{}, err
	}
	return reg.planTidy(keep), nil
}

func (r *registry) indirectRoot(mapping bazel.RepoMapping, used map[string]bool, path string) bool {
	if len(r.extension.RepoImports(r.repoName(path))) != 0 || len(r.overrideCalls(path)) != 0 {
		return true
	}
	return slices.ContainsFunc(r.repos(mapping, path), func(repo string) bool { return used[repo] })
}

func (r *registry) planTidy(keep map[string]bool) dependency.Edit {
	edit := dependency.Edit{}
	for _, path := range slices.Sorted(maps.Keys(r.pins)) {
		pin := r.pins[path]
		if pin.Indirect && !keep[path] {
			r.file.RemoveCalls(pin.call)
			edit.Results = append(edit.Results, "removed indirect "+path+"@"+pin.Version)
		}
	}
	if len(edit.Results) != 0 {
		edit.Save = r.file.Save
	}
	return edit
}

func retainedModules(ctx context.Context, w *bazel.Workspace, reg *registry, extraRoots []string, exclude string) (map[string]bool, error) {
	inherited, err := bazelGoVersions(ctx, w, reg.extension)
	if err != nil {
		return nil, err
	}
	graph, err := gomod.Reachable(sdkCommand(ctx, w), reg.modulePins(), inherited, extraRoots, exclude)
	if err != nil {
		return nil, err
	}
	keep := make(map[string]bool, len(graph))
	for _, item := range graph {
		keep[item.Path] = true
	}
	return keep, nil
}
