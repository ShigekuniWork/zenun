// Package typescript manages a pnpm registry and its rules_js links.
package typescript

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/mod/semver"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
)

const registryPackage = "third_party/ts"

type Backend struct{}

var _ dependency.Backend = Backend{}

func (Backend) Name() string { return "ts" }

func (Backend) Layout() dependency.Layout {
	return dependency.Layout{
		AliasPackage: registryPackage,
		Targets: bazel.TargetRules{
			LoadFrom: "@aspect_rules_ts//ts:defs.bzl",
			Kinds:    []string{"ts_project"},
			DepsAttr: "deps",
		},
		LocalLink: bazel.LocalLink{
			LoadFrom: "//third_party/ts:defs.bzl",
			Kind:     "npm_dependency",
			Prefix:   "node_modules/",
		},
	}
}

func (Backend) PackageIdentity(name string) (string, error) {
	if !packageName.MatchString(name) {
		return "", fmt.Errorf("expected an npm package name, got %q", name)
	}
	return name, nil
}

func (b Backend) Resolve(_ context.Context, w *bazel.Workspace, name string) (dependency.Package, error) {
	if _, err := b.PackageIdentity(name); err != nil {
		return dependency.Package{}, err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return dependency.Package{}, err
	}
	if reg.pins[name] == "" {
		return dependency.Package{}, fmt.Errorf("%s is not registered; first run seph ts add %s", name, name)
	}
	return dependency.Package{Identity: name, Label: linkLabel(name)}, nil
}

func (b Backend) MatchDependency(w *bazel.Workspace, _ bazel.RepoMapping, name string) (func(string) bool, error) {
	if _, err := b.PackageIdentity(name); err != nil {
		return nil, err
	}
	reg, err := readRegistry(w)
	if err != nil || reg.pins[name] == "" {
		return nil, err
	}
	return func(label string) bool { return label == linkLabel(name) }, nil
}

func linkLabel(name string) string {
	return "//" + registryPackage + ":node_modules/" + name
}

func (Backend) List(w *bazel.Workspace) ([]dependency.Registration, error) {
	reg, err := readRegistry(w)
	if err != nil {
		return nil, err
	}
	entries := make([]dependency.Registration, 0, len(reg.pins))
	for name, version := range reg.pins {
		entries = append(entries, dependency.Registration{Reference: name, Version: version})
	}
	return entries, nil
}

func (b Backend) Register(ctx context.Context, w *bazel.Workspace, reference string) (string, error) {
	return b.pin(ctx, w, reference, false)
}

func (b Backend) Update(ctx context.Context, w *bazel.Workspace, reference string) (string, error) {
	return b.pin(ctx, w, reference, true)
}

func (b Backend) pin(ctx context.Context, w *bazel.Workspace, reference string, update bool) (string, error) {
	name, version, err := b.splitReference(reference)
	if err != nil {
		return "", err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return "", err
	}
	current := reg.pins[name]
	if update && current == "" {
		return "", fmt.Errorf("%s is not registered; first run seph ts add %s", name, name)
	}
	if !update && current != "" {
		if version != "latest" && version != current {
			return "", fmt.Errorf("%s is pinned to %s; use seph ts update to change it", name, current)
		}
		return name + "@" + current, nil
	}

	edit, err := reg.pnpm(ctx, w, "add", "--save-exact", name+"@"+version)
	if err != nil {
		return "", err
	}
	selected := edit.pins[name]
	if selected == "" || (version != "latest" && selected != version) {
		return "", fmt.Errorf("pnpm did not pin %s to %s", name, version)
	}
	return name + "@" + selected, edit.save()
}

func (b Backend) splitReference(reference string) (string, string, error) {
	// The first @ in a scoped name is part of the package name.
	start := 0
	if strings.HasPrefix(reference, "@") {
		start = 1
	}
	name, version, explicit := strings.Cut(reference[start:], "@")
	name = reference[:start] + name
	if _, err := b.PackageIdentity(name); err != nil {
		return "", "", err
	}
	if !explicit {
		version = "latest"
	} else if !exactVersion(version) {
		return "", "", fmt.Errorf("expected an exact npm version, got %q", version)
	}
	return name, version, nil
}

func exactVersion(version string) bool {
	prefixed := "v" + version
	return semver.IsValid(prefixed) && semver.Canonical(prefixed) == prefixed
}

func (b Backend) PlanDelete(ctx context.Context, w *bazel.Workspace, name string) (dependency.Edit, error) {
	if _, err := b.PackageIdentity(name); err != nil {
		return dependency.Edit{}, err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return dependency.Edit{}, err
	}
	version := reg.pins[name]
	if version == "" {
		return dependency.Edit{}, fmt.Errorf("%s is not registered", name)
	}
	change, err := reg.pnpm(ctx, w, "remove", name)
	if err != nil {
		return dependency.Edit{}, err
	}
	if _, retained := change.pins[name]; retained {
		return dependency.Edit{}, fmt.Errorf("pnpm did not remove the direct pin for %s", name)
	}
	return dependency.Edit{Results: []string{"deleted " + name + "@" + version}, Save: change.save}, nil
}

func (Backend) PlanTidy(context.Context, *bazel.Workspace, map[string]bool) (dependency.Edit, error) {
	// pnpm maintains the transitive closure whenever a direct pin changes.
	return dependency.Edit{}, nil
}
