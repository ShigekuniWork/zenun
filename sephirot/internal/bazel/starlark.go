package bazel

import (
	"strings"

	"github.com/bazelbuild/buildtools/build"
)

// LabelName replaces each character outside ASCII letters and digits with
// an underscore. Distinct inputs can produce the same output.
func LabelName(s string) string {
	return strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			return c
		default:
			return '_'
		}
	}, s)
}

// IsIdent reports whether expr is the Starlark identifier name.
func IsIdent(expr build.Expr, name string) bool {
	value, ok := expr.(*build.Ident)
	return ok && value.Name == name
}

// StringValue returns the value of a Starlark string literal, or an empty string otherwise.
func StringValue(expr build.Expr) string {
	if value, ok := expr.(*build.StringExpr); ok {
		return value.Value
	}
	return ""
}

// Attr returns the value of a named argument, or nil if the call omits it.
func Attr(call *build.CallExpr, name string) build.Expr {
	for _, arg := range call.List {
		if pair, ok := arg.(*build.AssignExpr); ok && IsIdent(pair.LHS, name) {
			return pair.RHS
		}
	}
	return nil
}

// Ident builds a Starlark identifier AST node.
func Ident(name string) *build.Ident { return &build.Ident{Name: name} }

// String builds a Starlark string literal AST node.
func String(value string) *build.StringExpr { return &build.StringExpr{Value: value} }

// Keyword builds a named argument for a Starlark call.
func Keyword(name string, value build.Expr) *build.AssignExpr {
	return &build.AssignExpr{LHS: Ident(name), Op: "=", RHS: value}
}
