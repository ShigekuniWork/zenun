package bazel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bazelbuild/buildtools/build"
)

// TargetRules describes the rules and attribute a language uses for dependencies.
type TargetRules struct {
	// LoadFrom identifies the Starlark file whose loaded aliases are recognized.
	LoadFrom string
	Kinds    []string
	DepsAttr string
}

// Target is a BUILD rule with an editable dependency list.
type Target struct {
	rule *build.CallExpr
	attr string
	deps *build.ListExpr
}

// FindTarget selects the matching rule named requested. An empty name
// requires exactly one matching rule. An existing dependency attribute
// must be a list literal.
func (f *File) FindTarget(config TargetRules, requested string) (*Target, error) {
	kinds := make(map[string]bool, len(config.Kinds))
	for _, kind := range config.Kinds {
		kinds[kind] = true
	}
	for _, stmt := range f.AST.Stmt {
		load, ok := stmt.(*build.LoadStmt)
		if !ok || load.Module.Value != config.LoadFrom {
			continue
		}
		for i, name := range load.From {
			if slices.Contains(config.Kinds, name.Name) {
				kinds[load.To[i].Name] = true
			}
		}
	}

	var names []string
	var selected *build.CallExpr
	for _, stmt := range f.AST.Stmt {
		rule, ok := stmt.(*build.CallExpr)
		if !ok {
			continue
		}
		callee, ok := rule.X.(*build.Ident)
		if !ok || !kinds[callee.Name] {
			continue
		}
		name := StringValue(Attr(rule, "name"))
		if name != "" && (requested == "" || requested == name) {
			names = append(names, name)
			selected = rule
		}
	}
	if len(names) == 0 {
		if requested != "" {
			return nil, fmt.Errorf("%s has no supported target named %q", f.Path, requested)
		}
		return nil, fmt.Errorf("%s has no targets of kinds %s", f.Path, strings.Join(config.Kinds, ", "))
	}
	if len(names) > 1 {
		slices.Sort(names)
		return nil, fmt.Errorf("%s has multiple matching targets (%s). Specify --target", f.Path, strings.Join(names, ", "))
	}
	if deps := Attr(selected, config.DepsAttr); deps != nil {
		list, ok := deps.(*build.ListExpr)
		if !ok {
			return nil, fmt.Errorf("%s: %s uses a non-list %s expression", f.Path, names[0], config.DepsAttr)
		}
		return &Target{rule: selected, attr: config.DepsAttr, deps: list}, nil
	}
	return &Target{rule: selected, attr: config.DepsAttr}, nil
}

// AddDependency appends label and reports whether the list changed.
// Pass localLabel when the same label can appear in package-relative form.
func (t *Target) AddDependency(label, localLabel string) bool {
	if t.deps == nil {
		t.deps = &build.ListExpr{}
		t.rule.List = append(t.rule.List, Keyword(t.attr, t.deps))
	}
	for _, item := range t.deps.List {
		value := StringValue(item)
		if value == label || (localLabel != "" && value == localLabel) {
			return false
		}
	}
	t.deps.List = append(t.deps.List, String(label))
	return true
}

// AddPublicAlias adds a public alias for actual and reports whether the file
// changed. A preexisting target with that name must already be a public alias
// to actual.
func (f *File) AddPublicAlias(name, actual string) (bool, error) {
	for _, stmt := range f.AST.Stmt {
		rule, ok := stmt.(*build.CallExpr)
		if !ok || StringValue(Attr(rule, "name")) != name {
			continue
		}
		if IsIdent(rule.X, "alias") && StringValue(Attr(rule, "actual")) == actual {
			if visibility, ok := Attr(rule, "visibility").(*build.ListExpr); ok {
				for _, entry := range visibility.List {
					if StringValue(entry) == "//visibility:public" {
						return false, nil
					}
				}
			}
		}
		return false, fmt.Errorf("%s already defines a conflicting target %s", f.Path, name)
	}

	f.AST.Stmt = append(f.AST.Stmt, &build.CallExpr{
		X: Ident("alias"),
		List: []build.Expr{
			Keyword("name", String(name)),
			Keyword("actual", String(actual)),
			Keyword("visibility", &build.ListExpr{List: []build.Expr{String("//visibility:public")}}),
		},
		ForceMultiLine: true,
	})
	return true, nil
}

// RemoveDependency removes matching literal labels and reports whether the list changed.
// Pass localLabel when the same label can appear in package-relative form.
func (t *Target) RemoveDependency(label, localLabel string) bool {
	if t.deps == nil {
		return false
	}
	before := len(t.deps.List)
	t.deps.List = slices.DeleteFunc(t.deps.List, func(item build.Expr) bool {
		value := StringValue(item)
		return value == label || (localLabel != "" && value == localLabel)
	})
	return before != len(t.deps.List)
}

// Alias describes an alias with a literal name and destination in a BUILD file.
type Alias struct {
	Name   string
	Actual string
	call   *build.CallExpr
}

// Aliases returns the literal top-level aliases in source order.
func (f *File) Aliases() []Alias {
	var aliases []Alias
	for _, stmt := range f.AST.Stmt {
		call, ok := stmt.(*build.CallExpr)
		if !ok || !IsIdent(call.X, "alias") {
			continue
		}
		name, actual := StringValue(Attr(call, "name")), StringValue(Attr(call, "actual"))
		if name != "" && actual != "" {
			aliases = append(aliases, Alias{Name: name, Actual: actual, call: call})
		}
	}
	return aliases
}

// RemoveAliases removes declarations previously obtained from this file.
func (f *File) RemoveAliases(aliases []Alias) {
	calls := make([]*build.CallExpr, 0, len(aliases))
	for _, alias := range aliases {
		calls = append(calls, alias.call)
	}
	f.RemoveCalls(calls...)
}
