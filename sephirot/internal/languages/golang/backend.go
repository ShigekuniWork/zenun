// Package golang implements the Go backend using Gazelle's go_deps extension
// and the rules_go targets it generates.
package golang

import (
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
)

const (
	goPackage    = "third_party/go"
	registryName = goPackage + "/deps.MODULE.bazel"
)

// Backend manages Go modules and package aliases in third_party/go.
type Backend struct{}

var _ dependency.Backend = Backend{}

// Name returns the subcommand name used by seph.
func (Backend) Name() string { return "go" }

// Layout identifies the shared Go alias package and the rules_go rule kinds
// that accept Go dependencies.
func (Backend) Layout() dependency.Layout {
	return dependency.Layout{
		AliasPackage: goPackage,
		Targets: bazel.TargetRules{
			LoadFrom: "@rules_go//go:def.bzl",
			Kinds:    []string{"go_library", "go_binary", "go_test"},
			DepsAttr: "deps",
		},
	}
}
