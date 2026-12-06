package bazel

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// RepoMapping maps names visible from the root module to canonical repository names.
type RepoMapping map[string]string

// RepositoryMapping reads Bazel's repository mapping for the root module.
func (w *Workspace) RepositoryMapping(ctx context.Context) (RepoMapping, error) {
	output, err := w.Run(ctx, nil, "mod", "dump_repo_mapping", "--noshow_progress", "")
	if err != nil {
		return nil, err
	}
	var mapping RepoMapping
	if err := json.Unmarshal(output, &mapping); err != nil {
		return nil, fmt.Errorf("read Bazel repository mapping: %w", err)
	}
	return mapping, nil
}

// CanonicalLabel normalizes an apparent repository name and the main repository prefix.
func (m RepoMapping) CanonicalLabel(label string) string {
	repo, target, ok := strings.Cut(label, "//")
	if !ok {
		return label
	}
	switch {
	case repo == "", repo == "@", repo == "@@":
		return "//" + target
	case strings.HasPrefix(repo, "@@"):
		return label
	default:
		if canonical, ok := m[strings.TrimPrefix(repo, "@")]; ok {
			return "@@" + canonical + "//" + target
		}
		return label
	}
}

// LabelRepo returns the repository name in label, or an empty string for a local label.
func LabelRepo(label string) string {
	repo, _, _ := strings.Cut(label, "//")
	return strings.TrimLeft(repo, "@")
}

// Graph records explicit Bazel rule edges, across all select branches.
type Graph struct {
	Mapping RepoMapping
	inputs  map[string][]string
	users   map[string][]string
}

// DependencyGraph reads workspace rules and their external dependencies from Bazel.
// Implicit toolchain edges are omitted. Query failures prevent edits that depend on the graph.
func (w *Workspace) DependencyGraph(ctx context.Context) (*Graph, error) {
	mapping, err := w.RepositoryMapping(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := w.queryRules(ctx, "deps(//...)", "--noimplicit_deps")
	if err != nil {
		return nil, err
	}
	return newGraph(mapping, rules), nil
}

func newGraph(mapping RepoMapping, rules []QueryRule) *Graph {
	graph := &Graph{Mapping: mapping, inputs: make(map[string][]string), users: make(map[string][]string)}
	for _, rule := range rules {
		label := mapping.CanonicalLabel(rule.Label)
		graph.inputs[label] = nil
		for _, input := range rule.Inputs {
			dep := mapping.CanonicalLabel(input)
			graph.inputs[label] = append(graph.inputs[label], dep)
			graph.users[dep] = append(graph.users[dep], label)
		}
	}
	return graph
}

// HasUsers reports whether any rule explicitly references label.
func (g *Graph) HasUsers(label string) bool {
	return len(g.users[g.Mapping.CanonicalLabel(label)]) != 0
}

// Consumers finds workspace rules that depend on labels selected by match.
// Ignored rules are removed from traversal as if their BUILD declarations were absent.
func (g *Graph) Consumers(match func(string) bool, ignored map[string]bool) []string {
	var pending []string
	for input := range g.users {
		if match(input) && !ignored[input] {
			pending = append(pending, input)
		}
	}
	seen := make(map[string]bool)
	var consumers []string
	for len(pending) > 0 {
		label := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[label] || ignored[label] {
			continue
		}
		seen[label] = true
		pending = append(pending, g.users[label]...)
		if strings.HasPrefix(label, "//") && !match(label) {
			consumers = append(consumers, label)
		}
	}
	slices.Sort(consumers)
	return consumers
}

// Repositories returns external repositories reachable from workspace rules
// after ignoring the given workspace declarations.
func (g *Graph) Repositories(ignored map[string]bool) map[string]bool {
	var pending []string
	for label := range g.inputs {
		if strings.HasPrefix(label, "//") {
			pending = append(pending, label)
		}
	}
	repos, seen := make(map[string]bool), make(map[string]bool)
	for len(pending) > 0 {
		label := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if ignored[label] || seen[label] {
			continue
		}
		seen[label] = true
		pending = append(pending, g.inputs[label]...)
		if repo := LabelRepo(label); repo != "" {
			repos[repo] = true
		}
	}
	return repos
}
