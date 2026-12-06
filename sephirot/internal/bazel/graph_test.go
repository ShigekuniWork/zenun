package bazel

import (
	"slices"
	"testing"

	"github.com/bazelbuild/buildtools/build"
)

func TestGraphConsumersAndReachableRepositories(t *testing.T) {
	g := newGraph(RepoMapping{"lib": "gazelle++go_deps+lib"}, []QueryRule{
		{Label: "//third_party/go:lib_alias", Inputs: []string{"@lib//:lib"}},
		{Label: "//app:reader", Inputs: []string{"//third_party/go:lib_alias"}},
		{Label: "//app:test", Inputs: []string{"//app:reader"}},
		{Label: "@@gazelle++go_deps+lib//:lib", Inputs: []string{"@@gazelle++go_deps+other//:other"}},
		{Label: "//third_party/go:unused", Inputs: []string{"@@gazelle++go_deps+unused//:unused"}},
	})
	match := func(label string) bool { return LabelRepo(label) == "gazelle++go_deps+lib" }
	want := []string{"//app:reader", "//app:test", "//third_party/go:lib_alias"}
	if got := g.Consumers(match, nil); !slices.Equal(got, want) {
		t.Fatalf("consumers = %v, want %v", got, want)
	}
	if !g.HasUsers("//third_party/go:lib_alias") || g.HasUsers("//third_party/go:unused") {
		t.Fatal("unexpected direct users")
	}
	repos := g.Repositories(map[string]bool{"//third_party/go:unused": true})
	if len(repos) != 2 || !repos["gazelle++go_deps+lib"] || !repos["gazelle++go_deps+other"] {
		t.Fatalf("reachable repos: %v", repos)
	}
}

func TestRemoveDependencyKeepsOtherLabels(t *testing.T) {
	tree, err := build.ParseBuild("BUILD.bazel", []byte(`go_library(name = "lib", deps = [":dep", "//app:dep", "//other:dep"])`))
	if err != nil {
		t.Fatal(err)
	}
	f := &File{AST: tree}
	target, err := f.FindTarget(TargetRules{Kinds: []string{"go_library"}, DepsAttr: "deps"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !target.RemoveDependency("//app:dep", ":dep") || target.RemoveDependency("//app:dep", ":dep") {
		t.Fatal("expected removal followed by no change")
	}
	if len(target.deps.List) != 1 || StringValue(target.deps.List[0]) != "//other:dep" {
		t.Fatalf("unexpected deps: %v", target.deps.List)
	}
}
