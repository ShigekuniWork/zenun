package bazel

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bazelbuild/buildtools/build"
)

// Extension represents one Bzlmod extension usage in a MODULE.bazel file.
type Extension struct {
	file     *File
	variable string
	label    string
	name     string
	imports  map[string]string
	useRepo  *build.CallExpr
}

// ReadExtension finds the unique use_extension declaration for name and
// reads its use_repo mappings from file.
func ReadExtension(file *File, name string) (*Extension, error) {
	ext := &Extension{file: file, name: name, imports: make(map[string]string)}
	for _, stmt := range file.AST.Stmt {
		assignment, ok := stmt.(*build.AssignExpr)
		if !ok {
			continue
		}
		variable, ok := assignment.LHS.(*build.Ident)
		if !ok {
			continue
		}
		call, ok := assignment.RHS.(*build.CallExpr)
		if !ok || !IsIdent(call.X, "use_extension") || len(call.List) < 2 || StringValue(call.List[1]) != name {
			continue
		}
		if ext.variable != "" {
			return nil, fmt.Errorf("%s declares multiple %s extensions", file.Path, name)
		}
		ext.variable, ext.label = variable.Name, StringValue(call.List[0])
	}
	if ext.variable == "" {
		return nil, fmt.Errorf("%s does not declare the %s extension", file.Path, name)
	}
	for _, stmt := range file.AST.Stmt {
		call, ok := stmt.(*build.CallExpr)
		if !ok || !IsIdent(call.X, "use_repo") || len(call.List) == 0 || !IsIdent(call.List[0], ext.variable) {
			continue
		}
		if ext.useRepo == nil {
			ext.useRepo = call
		}
		for _, arg := range call.List[1:] {
			switch item := arg.(type) {
			case *build.StringExpr:
				ext.imports[item.Value] = item.Value
			case *build.AssignExpr:
				if alias, ok := item.LHS.(*build.Ident); ok {
					ext.imports[alias.Name] = StringValue(item.RHS)
				}
			}
		}
	}
	return ext, nil
}

// Tags returns the extension calls with the given tag name in source order.
func (e *Extension) Tags(name string) []*build.CallExpr {
	var tags []*build.CallExpr
	for _, stmt := range e.file.AST.Stmt {
		call, ok := stmt.(*build.CallExpr)
		if !ok {
			continue
		}
		if fn, ok := call.X.(*build.DotExpr); ok && IsIdent(fn.X, e.variable) && fn.Name == name {
			tags = append(tags, call)
		}
	}
	return tags
}

// AppendTag inserts a tag before the first use_repo call, or at the end of
// the file if the extension has no imports.
func (e *Extension) AppendTag(name string, args ...build.Expr) {
	call := &build.CallExpr{
		X:              &build.DotExpr{X: Ident(e.variable), Name: name},
		List:           args,
		ForceMultiLine: true,
	}
	for i, stmt := range e.file.AST.Stmt {
		if stmt == e.useRepo {
			e.file.AST.Stmt = slices.Insert(e.file.AST.Stmt, i, build.Expr(call))
			return
		}
	}
	e.file.AST.Stmt = append(e.file.AST.Stmt, call)
}

// ApparentRepo returns the imported name for a generated repository.
// It prefers the original name, then the first alias in lexical order.
// The result is empty if the repository has not been imported.
func (e *Extension) ApparentRepo(repo string) string {
	if e.imports[repo] == repo {
		return repo
	}
	var result string
	for alias, name := range e.imports {
		if name == repo && (result == "" || alias < result) {
			result = alias
		}
	}
	return result
}

// ImportRepo exposes a generated repository under its original name unless
// it is already imported. It reports a conflict if that name is taken.
func (e *Extension) ImportRepo(repo string) error {
	if e.ApparentRepo(repo) != "" {
		return nil
	}
	if other := e.imports[repo]; other != "" {
		return fmt.Errorf("Bazel repository name %s is already used for %s", repo, other)
	}
	e.imports[repo] = repo
	if e.useRepo == nil {
		e.useRepo = &build.CallExpr{X: Ident("use_repo"), List: []build.Expr{Ident(e.variable), String(repo)}}
		e.file.AST.Stmt = append(e.file.AST.Stmt, e.useRepo)
		return nil
	}
	// Positional imports must precede named aliases.
	for i, arg := range e.useRepo.List {
		if _, ok := arg.(*build.AssignExpr); ok {
			e.useRepo.List = slices.Insert(e.useRepo.List, i, build.Expr(String(repo)))
			return nil
		}
	}
	e.useRepo.List = append(e.useRepo.List, String(repo))
	return nil
}

// RepoImports returns the names under which the generated repository is exposed.
func (e *Extension) RepoImports(repo string) []string {
	var names []string
	for apparent, generated := range e.imports {
		if generated == repo {
			names = append(names, apparent)
		}
	}
	slices.Sort(names)
	return names
}

// UnimportRepo removes all apparent names for repo from this extension's use_repo calls.
func (e *Extension) UnimportRepo(repo string) {
	e.useRepo = nil
	e.file.AST.Stmt = slices.DeleteFunc(e.file.AST.Stmt, func(stmt build.Expr) bool {
		call, ok := stmt.(*build.CallExpr)
		if !ok || !IsIdent(call.X, "use_repo") || len(call.List) == 0 || !IsIdent(call.List[0], e.variable) {
			return false
		}
		call.List = slices.DeleteFunc(call.List, func(arg build.Expr) bool {
			if pair, ok := arg.(*build.AssignExpr); ok {
				return StringValue(pair.RHS) == repo
			}
			return StringValue(arg) == repo
		})
		if len(call.List) == 1 {
			return true
		}
		if e.useRepo == nil {
			e.useRepo = call
		}
		return false
	})
	for _, apparent := range e.RepoImports(repo) {
		delete(e.imports, apparent)
	}
}

// GeneratedRepo returns the canonical name of a repository generated by this
// extension, without the leading @@.
func (e *Extension) GeneratedRepo(mapping RepoMapping, name string) string {
	return e.repoPrefix(mapping) + name
}

func (e *Extension) repoPrefix(rootRepos RepoMapping) string {
	repoLabel, _, _ := strings.Cut(e.label, "//")
	repo, canonical := strings.CutPrefix(repoLabel, "@@")
	if !canonical {
		repo = rootRepos[strings.TrimPrefix(repoLabel, "@")]
	}
	// Prefer the canonical prefix reported by Bazel for an existing import.
	for apparent, original := range e.imports {
		if group, ok := strings.CutSuffix(rootRepos[apparent], original); ok &&
			strings.HasPrefix(group, repo+"+") && strings.HasSuffix(group, "+"+e.name+"+") {
			return group
		}
	}
	return repo + "+" + e.name + "+"
}

// RepositoryRules asks Bazel for the resolved repository declarations of kind
// generated by this extension, including repositories absent from use_repo.
func (e *Extension) RepositoryRules(ctx context.Context, w *Workspace, kind string) ([]*build.CallExpr, error) {
	rootRepos, err := w.RepositoryMapping(ctx)
	if err != nil {
		return nil, err
	}
	prefix := e.repoPrefix(rootRepos)
	output, err := w.Run(ctx, nil, "mod", "show_repo", "--noshow_progress", "--all_repos")
	if err != nil {
		return nil, err
	}
	var rules []*build.CallExpr
	for _, entry := range strings.Split(string(output), "\n## ") {
		header, source, _ := strings.Cut(strings.TrimPrefix(entry, "## "), "\n")
		if !strings.HasPrefix(header, "@@"+prefix) || !strings.Contains(source, "\n"+kind+"(") {
			continue
		}
		file, err := build.ParseWorkspace("bazel mod show_repo", []byte(source))
		if err != nil {
			return nil, err
		}
		for _, stmt := range file.Stmt {
			if call, ok := stmt.(*build.CallExpr); ok && IsIdent(call.X, kind) {
				rules = append(rules, call)
			}
		}
	}
	return rules, nil
}
