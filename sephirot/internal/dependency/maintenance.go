package dependency

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"zenun/sephirot/internal/bazel"
)

// Registration describes a pinned entry in a language's shared registry.
type Registration struct {
	Reference string
	Version   string
	Indirect  bool
}

// Edit is a validated registry change that can be committed once by Save.
// Results describes the changes that callers can report after a successful save.
type Edit struct {
	Results []string
	Save    func() error
}

// Remove drops a shared dependency label from one consumer. It returns an
// empty label when the target already has no matching dependency.
func (s Service) Remove(ctx context.Context, reference, targetName string) (string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Close()

	identity, err := s.backend.PackageIdentity(reference)
	if err != nil {
		return "", err
	}
	file, target, err := s.consumer(targetName)
	if err != nil {
		return "", err
	}
	pkg, name := s.backend.Layout().AliasPackage, aliasName(identity)
	label := packageLabel(pkg, name)
	var local string
	if s.workspace.Dir() == filepath.Join(s.workspace.Root(), pkg) {
		local = ":" + name
	}
	if !target.RemoveDependency(label, local) {
		return "", nil
	}
	return label, file.Save()
}

// List returns the registry entries in reference order.
func (s Service) List() ([]Registration, error) {
	entries, err := s.backend.List(s.workspace)
	slices.SortFunc(entries, func(a, b Registration) int { return strings.Compare(a.Reference, b.Reference) })
	return entries, err
}

// Update changes the selected version of a registered dependency.
func (s Service) Update(ctx context.Context, reference string) (string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	return s.backend.Update(ctx, s.workspace, reference)
}

// Query returns the workspace targets that depend on a registered module or
// on a specific package. The shared aliases themselves are omitted.
func (s Service) Query(ctx context.Context, reference string) ([]string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	graph, err := s.workspace.DependencyGraph(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := s.backend.Repositories(s.workspace, graph.Mapping, reference)
	if err != nil {
		return nil, err
	}
	match := repoMatcher(repos)
	if len(repos) == 0 {
		pkg, err := s.backend.Resolve(ctx, s.workspace, reference)
		if err != nil {
			return nil, err
		}
		label := graph.Mapping.CanonicalLabel(pkg.Label)
		alias := packageLabel(s.backend.Layout().AliasPackage, aliasName(pkg.Identity))
		match = func(input string) bool { return input == label || input == alias }
	}
	central, err := s.aliasFile()
	if err != nil {
		return nil, err
	}
	pkg := s.backend.Layout().AliasPackage
	aliases := make(map[string]bool)
	for _, alias := range central.Aliases() {
		aliases[packageLabel(pkg, alias.Name)] = true
	}
	return slices.DeleteFunc(graph.Consumers(match, nil), func(label string) bool { return aliases[label] }), nil
}

// Delete removes a shared registry entry and its aliases once no workspace
// consumer depends on them. The backend may retain a transitive pin.
func (s Service) Delete(ctx context.Context, reference string) ([]string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	graph, err := s.workspace.DependencyGraph(ctx)
	if err != nil {
		return nil, err
	}
	repos, err := s.backend.Repositories(s.workspace, graph.Mapping, reference)
	if err != nil {
		return nil, err
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("%s is not registered", reference)
	}
	central, err := s.aliasFile()
	if err != nil {
		return nil, err
	}
	match := repoMatcher(repos)
	var aliases []bazel.Alias
	ignored := make(map[string]bool)
	for _, alias := range central.Aliases() {
		if !match(graph.Mapping.CanonicalLabel(alias.Actual)) {
			continue
		}
		label := packageLabel(s.backend.Layout().AliasPackage, alias.Name)
		// This alias may be removed only when nothing points to it.
		if !graph.HasUsers(label) {
			aliases = append(aliases, alias)
			ignored[label] = true
		}
	}
	if consumers := graph.Consumers(match, ignored); len(consumers) != 0 {
		return nil, fmt.Errorf("cannot delete %s; still used by %s", reference, strings.Join(consumers, ", "))
	}
	edit, err := s.backend.PlanDelete(ctx, s.workspace, reference)
	if err != nil {
		return nil, err
	}
	return saveCleanup(central, aliases, edit)
}

var generatedAlias = regexp.MustCompile(`^[a-zA-Z0-9_]+_[0-9a-f]{12}$`)

// Tidy removes unused generated aliases and plans registry cleanup around the
// repositories still reached by workspace rules.
func (s Service) Tidy(ctx context.Context) ([]string, error) {
	lock, err := s.workspace.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	graph, err := s.workspace.DependencyGraph(ctx)
	if err != nil {
		return nil, err
	}
	central, err := s.aliasFile()
	if err != nil {
		return nil, err
	}
	var aliases []bazel.Alias
	ignored := make(map[string]bool)
	for _, alias := range central.Aliases() {
		label := packageLabel(s.backend.Layout().AliasPackage, alias.Name)
		if generatedAlias.MatchString(alias.Name) && bazel.LabelRepo(alias.Actual) != "" && !graph.HasUsers(label) {
			aliases = append(aliases, alias)
			ignored[label] = true
		}
	}
	edit, err := s.backend.PlanTidy(ctx, s.workspace, graph.Repositories(ignored))
	if err != nil {
		return nil, err
	}
	results, err := saveCleanup(central, aliases, edit)
	if err != nil {
		return nil, err
	}
	for _, alias := range aliases {
		results = append(results, "removed alias "+packageLabel(s.backend.Layout().AliasPackage, alias.Name))
	}
	return results, nil
}

func (s Service) aliasFile() (*bazel.File, error) {
	return bazel.ReadBuildFile(filepath.Join(s.workspace.Root(), s.backend.Layout().AliasPackage))
}

func repoMatcher(repos []string) func(string) bool {
	return func(label string) bool { return slices.Contains(repos, bazel.LabelRepo(label)) }
}

func saveCleanup(central *bazel.File, aliases []bazel.Alias, edit Edit) ([]string, error) {
	// Remove unused aliases before their repositories, so a failed registry write
	// leaves a graph that is still buildable and can be retried.
	if len(aliases) != 0 {
		central.RemoveAliases(aliases)
		if err := central.Save(); err != nil {
			return nil, err
		}
	}
	if edit.Save != nil {
		if err := edit.Save(); err != nil {
			return nil, err
		}
	}
	return edit.Results, nil
}
