package golang

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/module"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
)

// Resolve finds the go_library that provides importPath. The containing
// module must be registered as a direct dependency.
func (b Backend) Resolve(ctx context.Context, w *bazel.Workspace, importPath string) (dependency.Package, error) {
	if _, err := b.PackageIdentity(importPath); err != nil {
		return dependency.Package{}, err
	}
	reg, err := readRegistry(w)
	if err != nil {
		return dependency.Package{}, err
	}
	var modulePath string
	for path := range reg.pins {
		if (importPath == path || strings.HasPrefix(importPath, path+"/")) && len(path) > len(modulePath) {
			modulePath = path
		}
	}
	if modulePath == "" {
		return dependency.Package{}, fmt.Errorf("%s has no registered Go module; first run seph go add <module>", importPath)
	}
	repo := reg.extension.ApparentRepo(reg.repoName(modulePath))
	if reg.pins[modulePath].Indirect || repo == "" {
		return dependency.Package{}, fmt.Errorf("%s is not registered as a direct dependency; first run seph go add %s", importPath, modulePath)
	}

	subpackage := strings.TrimPrefix(strings.TrimPrefix(importPath, modulePath), "/")
	label, err := queryGoLibrary(ctx, w, repo, subpackage, importPath)
	if err != nil {
		return dependency.Package{}, err
	}
	return dependency.Package{Identity: importPath, Label: label}, nil
}

// PackageIdentity validates a Go import path without loading a repository.
func (Backend) PackageIdentity(reference string) (string, error) {
	if err := module.CheckImportPath(reference); err != nil {
		return "", err
	}
	return reference, nil
}

func queryGoLibrary(ctx context.Context, w *bazel.Workspace, repo, subpackage, importPath string) (string, error) {
	pkg := "@" + repo + "//" + subpackage
	query := `kind("^go_library rule$", ` + strconv.Quote(pkg+":all") + ")"
	rules, err := w.QueryRules(ctx, query)
	if err != nil {
		return "", fmt.Errorf("resolve Go package %s: %w", importPath, err)
	}
	var labels []string
	for _, rule := range rules {
		_, suffix, ok := strings.Cut(rule.Label, "//")
		if ok && strings.HasPrefix(suffix, subpackage+":") && rule.StringAttr("importpath") == importPath {
			labels = append(labels, "@"+repo+"//"+suffix)
		}
	}
	if len(labels) == 1 {
		return labels[0], nil
	}
	if len(labels) == 0 {
		return "", fmt.Errorf("no go_library in %s provides %s", pkg, importPath)
	}
	slices.Sort(labels)
	return "", fmt.Errorf("multiple go_library targets provide %s: %s", importPath, strings.Join(labels, ", "))
}
