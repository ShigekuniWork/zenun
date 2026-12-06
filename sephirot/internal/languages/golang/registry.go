package golang

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bazelbuild/buildtools/build"
	"golang.org/x/mod/module"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/languages/golang/gomod"
)

type pin struct {
	gomod.Pin
	call *build.CallExpr
}

type registry struct {
	file      *bazel.File
	extension *bazel.Extension
	pins      map[string]pin
	overrides map[string]string
}

func readRegistry(w *bazel.Workspace) (*registry, error) {
	file, err := bazel.ReadFile(filepath.Join(w.Root(), registryName), build.ParseModule)
	if err != nil {
		return nil, fmt.Errorf("read Go registry: %w", err)
	}
	ext, err := bazel.ReadExtension(file, "go_deps")
	if err != nil {
		return nil, err
	}
	reg := &registry{
		file:      file,
		extension: ext,
		pins:      make(map[string]pin),
		overrides: make(map[string]string),
	}
	for _, call := range ext.Tags("module") {
		if err := reg.readPin(call); err != nil {
			return nil, err
		}
	}
	for _, call := range ext.Tags("module_override") {
		if name := bazel.StringValue(bazel.Attr(call, "repo_name")); name != "" {
			reg.overrides[bazel.StringValue(bazel.Attr(call, "path"))] = name
		}
	}
	return reg, nil
}

func (r *registry) readPin(call *build.CallExpr) error {
	path := bazel.StringValue(bazel.Attr(call, "path"))
	version := bazel.StringValue(bazel.Attr(call, "version"))
	if version != "" && !strings.HasPrefix(version, "v") {
		version = "v" + version
	}
	if err := module.Check(path, version); err != nil {
		return fmt.Errorf("%s: %w", registryName, err)
	}
	if _, exists := r.pins[path]; exists {
		return fmt.Errorf("%s declares %s more than once", registryName, path)
	}
	indirect := bazel.Attr(call, "indirect")
	if indirect != nil && !bazel.IsIdent(indirect, "True") && !bazel.IsIdent(indirect, "False") {
		return fmt.Errorf("%s: expected a literal indirect value for %s", registryName, path)
	}
	r.pins[path] = pin{
		Pin:  gomod.Pin{Version: version, Sum: bazel.StringValue(bazel.Attr(call, "sum")), Indirect: bazel.IsIdent(indirect, "True")},
		call: call,
	}
	return nil
}

func (r *registry) repoName(path string) string {
	if override := r.overrides[path]; override != "" {
		return override
	}
	host, rest, _ := strings.Cut(path, "/")
	parts := strings.Split(host, ".")
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	if rest != "" {
		parts = append(parts, rest)
	}
	return bazel.LabelName(strings.ToLower(strings.Join(parts, "_")))
}

func (r *registry) addPin(path string, item gomod.Pin) {
	args := []build.Expr{
		bazel.Keyword("path", bazel.String(path)),
		bazel.Keyword("version", bazel.String(item.Version)),
		bazel.Keyword("sum", bazel.String(item.Sum)),
	}
	if item.Indirect {
		args = append(args, bazel.Keyword("indirect", bazel.Ident("True")))
	}
	r.extension.AppendTag("module", args...)
}

func (r *registry) modulePins() map[string]gomod.Pin {
	pins := make(map[string]gomod.Pin, len(r.pins))
	for path, entry := range r.pins {
		pins[path] = entry.Pin
	}
	return pins
}

func setTagAttr(call *build.CallExpr, name string, value build.Expr) {
	for _, arg := range call.List {
		if pair, ok := arg.(*build.AssignExpr); ok && bazel.IsIdent(pair.LHS, name) {
			if old, ok := pair.RHS.(*build.StringExpr); ok {
				if next, ok := value.(*build.StringExpr); ok {
					old.Value = next.Value
					old.Token = ""
					return
				}
			}
			pair.RHS = value
			return
		}
	}
	call.List = append(call.List, bazel.Keyword(name, value))
}

func (r *registry) applyGraph(requested string, graph []gomod.Module) error {
	repos := make(map[string]string, len(r.pins))
	for path := range r.pins {
		repos[r.repoName(path)] = path
	}
	for _, selected := range graph {
		repo := r.repoName(selected.Path)
		if other, exists := repos[repo]; exists && other != selected.Path {
			return fmt.Errorf("Go modules %s and %s both use Bazel repository %s", other, selected.Path, repo)
		}
		repos[repo] = selected.Path
	}
	for _, selected := range graph {
		current, exists := r.pins[selected.Path]
		if !exists {
			r.addPin(selected.Path, gomod.Pin{
				Version: selected.Version, Sum: selected.Sum, Indirect: selected.Path != requested,
			})
			continue
		}
		if current.Version != selected.Version {
			setTagAttr(current.call, "version", bazel.String(selected.Version))
		}
		if current.Sum != selected.Sum {
			setTagAttr(current.call, "sum", bazel.String(selected.Sum))
		}
	}
	return nil
}

var overrideTags = []string{"module_override", "archive_override", "gazelle_override"}

func (r *registry) overrideCalls(path string) []*build.CallExpr {
	var matches []*build.CallExpr
	for _, kind := range overrideTags {
		for _, call := range r.extension.Tags(kind) {
			if bazel.StringValue(bazel.Attr(call, "path")) == path {
				matches = append(matches, call)
			}
		}
	}
	return matches
}

func (r *registry) repos(mapping bazel.RepoMapping, path string) []string {
	name := r.repoName(path)
	repos := []string{r.extension.GeneratedRepo(mapping, name)}
	for _, apparent := range r.extension.RepoImports(name) {
		if canonical := mapping[apparent]; canonical != "" && !slices.Contains(repos, canonical) {
			repos = append(repos, canonical)
		}
	}
	return repos
}
