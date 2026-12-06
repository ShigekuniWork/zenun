package golang

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/languages/golang/gomod"
)

// Register pins a module and its dependencies in the shared go_deps extension.
// The argument is a module path with an optional @version. An unpinned module
// without an explicit version resolves to latest. Existing pins cannot change.
func (Backend) Register(ctx context.Context, w *bazel.Workspace, arg string) (string, error) {
	path, wanted, err := moduleReference(arg)
	if err != nil {
		return "", err
	}

	reg, err := readRegistry(w)
	if err != nil {
		return "", err
	}
	if current, ok := reg.pins[path]; ok {
		if wanted != "latest" && current.Version != wanted {
			return "", gomod.VersionConflict(path, current.Version, wanted)
		}
		if !current.Indirect && reg.extension.ApparentRepo(reg.repoName(path)) != "" {
			return path + "@" + current.Version, nil
		}
		if current.Indirect {
			setTagAttr(current.call, "indirect", bazel.Ident("False"))
		}
		if err := reg.extension.ImportRepo(reg.repoName(path)); err != nil {
			return "", err
		}
		return path + "@" + current.Version, reg.file.Save()
	}

	inherited, err := bazelGoVersions(ctx, w, reg.extension)
	if err != nil {
		return "", err
	}
	requested, pins, err := gomod.Resolve(sdkCommand(ctx, w), reg.modulePins(), inherited, path, wanted)
	if err != nil {
		return "", err
	}
	if err := reg.applyGraph(path, pins); err != nil {
		return "", err
	}
	if err := reg.extension.ImportRepo(reg.repoName(path)); err != nil {
		return "", err
	}
	return path + "@" + requested, reg.file.Save()
}

func moduleReference(arg string) (string, string, error) {
	path, version, explicit := strings.Cut(arg, "@")
	if err := module.CheckPath(path); err != nil {
		return "", "", err
	}
	if !explicit {
		return path, "latest", nil
	}
	if err := module.Check(path, version); err != nil {
		return "", "", err
	}
	if module.CanonicalVersion(version) != version {
		return "", "", fmt.Errorf("expected a canonical Go module version, got %q", version)
	}
	return path, version, nil
}

func sdkCommand(ctx context.Context, w *bazel.Workspace) func(...string) ([]byte, error) {
	return func(args ...string) ([]byte, error) {
		bazelArgs := []string{"run", "--noshow_progress", "@rules_go//go", "--"}
		env := []string{"GO111MODULE=on", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local"}
		return w.Run(ctx, env, append(bazelArgs, args...)...)
	}
}

func bazelGoVersions(ctx context.Context, w *bazel.Workspace, ext *bazel.Extension) (map[string]string, error) {
	rules, err := ext.RepositoryRules(ctx, w, "go_repository")
	if err != nil {
		return nil, err
	}
	versions := make(map[string]string)
	for _, rule := range rules {
		path := bazel.StringValue(bazel.Attr(rule, "importpath"))
		version := bazel.StringValue(bazel.Attr(rule, "version"))
		if path != "" && semver.IsValid(version) {
			versions[path] = version
		}
	}
	return versions, nil
}
