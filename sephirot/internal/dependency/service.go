// Package dependency coordinates dependency registration and BUILD edits
// across language backends.
package dependency

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"

	"zenun/sephirot/internal/bazel"
)

// Backend owns language-specific registration and external target resolution.
// The service holds the workspace lock when it calls Register or Resolve.
type Backend interface {
	// Name is the language identifier used as the seph subcommand.
	Name() string
	// Layout defines the shared alias package and supported consumer rules.
	Layout() Layout
	// Register writes the language's shared dependency definition and returns the resolved reference.
	Register(context.Context, *bazel.Workspace, string) (string, error)
	// Resolve looks up an already registered package and returns its external Bazel target.
	Resolve(context.Context, *bazel.Workspace, string) (Package, error)
	// PackageIdentity normalizes a package reference without requiring its repository.
	PackageIdentity(string) (string, error)
	// List reads the shared registry and returns its registered dependencies.
	List(*bazel.Workspace) ([]Registration, error)
	// MatchDependency selects graph labels for an exact registry entry.
	// An unknown reference returns a nil matcher.
	MatchDependency(*bazel.Workspace, bazel.RepoMapping, string) (func(string) bool, error)
	// Update writes a new version for an already registered dependency.
	Update(context.Context, *bazel.Workspace, string) (string, error)
	// PlanDelete prepares a registry edit after the service checks workspace consumers.
	PlanDelete(context.Context, *bazel.Workspace, string) (Edit, error)
	// PlanTidy prepares a registry edit, preserving repositories reached by workspace rules.
	PlanTidy(context.Context, *bazel.Workspace, map[string]bool) (Edit, error)
}

// Layout describes where a language exposes aliases and which rules may consume them.
type Layout struct {
	// AliasPackage is the workspace-relative Bazel package that owns the aliases.
	AliasPackage string
	Targets      bazel.TargetRules
	LocalLink    bazel.LocalLink
}

// Package identifies a registered package and its external Bazel target.
type Package struct {
	// Identity is the canonical package name used to derive a stable alias.
	Identity string
	Label    string
}

// Service applies dependency changes for one language in a Bazel workspace.
// It serializes edits with other seph invocations in the same workspace.
type Service struct {
	workspace *bazel.Workspace
	backend   Backend
}

// New returns a service that delegates language-specific operations to backend.
func New(workspace *bazel.Workspace, backend Backend) Service {
	return Service{workspace: workspace, backend: backend}
}

// Add registers reference in the shared dependency definitions and returns
// the resolved reference. The backend defines the reference syntax.
func (s Service) Add(ctx context.Context, reference string) (string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	return s.backend.Register(ctx, s.workspace, reference)
}

// Use adds a registered package to a target in the invocation directory and
// returns the shared alias label. An empty targetName requires exactly one
// supported target in that directory.
func (s Service) Use(ctx context.Context, reference, targetName string) (string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Close()

	layout := s.backend.Layout()
	consumer, target, err := s.consumer(targetName)
	if err != nil {
		return "", err
	}
	central, err := bazel.ReadBuildFile(filepath.Join(s.workspace.Root(), layout.AliasPackage))
	if err != nil {
		return "", err
	}
	if consumer.Path == central.Path {
		central = consumer
	}
	pkg, err := s.backend.Resolve(ctx, s.workspace, reference)
	if err != nil {
		return "", err
	}
	name := aliasName(pkg.Identity)
	label := packageLabel(layout.AliasPackage, name)
	aliasChanged, err := central.AddPublicAlias(name, pkg.Label)
	if err != nil {
		return "", err
	}
	if central == consumer {
		depsChanged := target.AddDependency(label, ":"+name)
		if aliasChanged || depsChanged {
			return label, central.Save()
		}
		return label, nil
	}
	depLabel := label
	absoluteLink := ""
	linkChanged := false
	if layout.LocalLink.Kind != "" {
		local := layout.LocalLink.Prefix + pkg.Identity
		linkChanged, err = consumer.AddLocalLink(layout.LocalLink, local, label)
		if err != nil {
			return "", err
		}
		depLabel = ":" + local
		absoluteLink = packageLabel(s.workspace.Package(), local)
	}
	depsChanged := target.AddDependency(depLabel, absoluteLink)
	// Save the alias first so an interruption never leaves a dangling dependency.
	if aliasChanged {
		if err := central.Save(); err != nil {
			return "", err
		}
	}
	if depsChanged || linkChanged {
		return label, consumer.Save()
	}
	return label, nil
}

func (s Service) consumer(name string) (*bazel.File, *bazel.Target, error) {
	file, err := bazel.ReadBuildFile(s.workspace.Dir())
	if err != nil {
		return nil, nil, fmt.Errorf("read BUILD file in %s: %w", s.workspace.Dir(), err)
	}
	target, err := file.FindTarget(s.backend.Layout().Targets, name)
	return file, target, err
}

func aliasName(identity string) string {
	hash := sha256.Sum256([]byte(identity))
	return fmt.Sprintf("%s_%x", bazel.LabelName(identity), hash[:6])
}

func packageLabel(pkg, name string) string {
	return "//" + pkg + ":" + name
}
