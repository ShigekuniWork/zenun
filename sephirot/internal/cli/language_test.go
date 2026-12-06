package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
)

type pythonBackend struct {
	registered string
	updated    string
	deleted    string
}

func (*pythonBackend) Name() string { return "python" }

func (*pythonBackend) Layout() dependency.Layout {
	return dependency.Layout{
		AliasPackage: "third_party/python",
		Targets: bazel.TargetRules{
			LoadFrom: "@rules_python//python:defs.bzl",
			Kinds:    []string{"py_library"},
			DepsAttr: "deps",
		},
	}
}

func (b *pythonBackend) Register(_ context.Context, _ *bazel.Workspace, name string) (string, error) {
	b.registered = name
	return name + "==1.0", nil
}

func (*pythonBackend) Resolve(_ context.Context, _ *bazel.Workspace, name string) (dependency.Package, error) {
	return dependency.Package{Identity: name, Label: "@pip//" + name}, nil
}

func (*pythonBackend) PackageIdentity(name string) (string, error) { return name, nil }

func (*pythonBackend) List(*bazel.Workspace) ([]dependency.Registration, error) {
	return []dependency.Registration{
		{Reference: "urllib3", Version: "2.0", Indirect: true},
		{Reference: "requests", Version: "1.0"},
	}, nil
}

func (*pythonBackend) MatchDependency(*bazel.Workspace, bazel.RepoMapping, string) (func(string) bool, error) {
	return func(label string) bool { return bazel.LabelRepo(label) == "pip" }, nil
}

func (b *pythonBackend) Update(_ context.Context, _ *bazel.Workspace, name string) (string, error) {
	b.updated = name
	return name, nil
}

func (b *pythonBackend) PlanDelete(_ context.Context, _ *bazel.Workspace, reference string) (dependency.Edit, error) {
	return dependency.Edit{
		Results: []string{"deleted " + reference},
		Save: func() error {
			b.deleted = reference
			return nil
		},
	}, nil
}

func (*pythonBackend) PlanTidy(context.Context, *bazel.Workspace, map[string]bool) (dependency.Edit, error) {
	return dependency.Edit{}, nil
}

func TestCommandsUseAnotherBackend(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"MODULE.bazel":                   "module(name = \"example\")\n",
		"third_party/python/BUILD.bazel": "",
		"app/BUILD.bazel": "load(\"@rules_python//python:defs.bzl\", library = \"py_library\")\n" +
			"library(name = \"app\")\n",
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("BUILD_WORKING_DIRECTORY", filepath.Join(root, "app"))
	backend := &pythonBackend{}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := NewCommand(backend)
		cmd.SetArgs(append([]string{"python"}, args...))
		cmd.SetOut(&out)
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out.String())
	}

	if result := run("add", "requests"); result != "requests==1.0" || backend.registered != "requests" {
		t.Fatalf("backend registration returned %q and recorded %q", result, backend.registered)
	}
	label := run("use", "requests")
	if !strings.HasPrefix(label, "//third_party/python:requests_") {
		t.Fatalf("unexpected dependency label: %q", label)
	}
	run("use", "requests")
	for name, expected := range map[string]string{
		"third_party/python/BUILD.bazel": `actual = "@pip//requests"`,
		"app/BUILD.bazel":                `deps = ["` + label + `"]`,
	} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(data), expected) != 1 {
			t.Fatalf("%s should contain one %q, got:\n%s", name, expected, data)
		}
	}
	if result := run("list"); result != "requests\t1.0\tdirect\nurllib3\t2.0\tindirect" {
		t.Fatalf("unexpected list: %q", result)
	}
	if result := run("update", "requests==2.0"); result != "requests==2.0" || backend.updated != result {
		t.Fatalf("unexpected update: %q (%q)", result, backend.updated)
	}
	if result := run("remove", "requests", "--target", "app"); result != label {
		t.Fatalf("unexpected removed label: %q", result)
	}
	if result := run("remove", "requests"); result != "" {
		t.Fatalf("repeated remove: %q", result)
	}
	consumer, err := os.ReadFile(filepath.Join(root, "app/BUILD.bazel"))
	if err != nil || strings.Contains(string(consumer), label) {
		t.Fatalf("consumer after remove: %s (%v)", consumer, err)
	}
	central, err := os.ReadFile(filepath.Join(root, "third_party/python/BUILD.bazel"))
	if err != nil || !strings.Contains(string(central), "requests_") {
		t.Fatalf("shared alias after remove: %s (%v)", central, err)
	}

}

func TestMaintenanceProtectsAndCleansSharedAliases(t *testing.T) {
	root := t.TempDir()
	central := filepath.Join(root, "third_party/python/BUILD.bazel")
	graph := filepath.Join(root, "graph.json")
	fake := filepath.Join(root, "bazel")
	if err := os.MkdirAll(filepath.Dir(central), 0700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(root, "MODULE.bazel"): "module(name = \"example\")\n",
		central: `alias(name = "requests_123456789abc", actual = "@pip//requests:requests")
alias(name = "manual", actual = "@other//:lib")
`,
		fake: `#!/bin/sh
case "$1" in
  mod) printf '%s\n' '{"pip":"pip", "other":"other"}' ;;
  query) cat "$SEPH_TEST_GRAPH" ;;
  *) exit 1 ;;
esac
`,
	} {
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const aliasRules = `{"rule":{"name":"//third_party/python:requests_123456789abc","ruleInput":["@pip//requests:requests"]}}
{"rule":{"name":"//third_party/python:manual","ruleInput":["@other//:lib"]}}
`
	graphContents := aliasRules + `{"rule":{"name":"//app:consumer","ruleInput":["//third_party/python:requests_123456789abc"]}}` + "\n"
	if err := os.WriteFile(graph, []byte(graphContents), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BAZEL", fake)
	t.Setenv("SEPH_TEST_GRAPH", graph)
	t.Setenv("BUILD_WORKING_DIRECTORY", root)
	backend := &pythonBackend{}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := NewCommand(backend)
		cmd.SetArgs(append([]string{"python"}, args...))
		cmd.SetOut(&out)
		err := cmd.ExecuteContext(context.Background())
		return strings.TrimSpace(out.String()), err
	}
	if result, err := run("query", "requests"); err != nil || result != "//app:consumer" {
		t.Fatalf("query = %q (%v)", result, err)
	}
	before, err := os.ReadFile(central)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run("delete", "requests"); err == nil || !strings.Contains(err.Error(), "//app:consumer") {
		t.Fatalf("delete should find the consumer: %v", err)
	}
	if after, err := os.ReadFile(central); err != nil || !bytes.Equal(before, after) || backend.deleted != "" {
		t.Fatalf("refused delete changed workspace: %s (%v)", after, err)
	}
	if err := os.WriteFile(graph, []byte(aliasRules), 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := run("tidy"); err != nil || result != "removed alias //third_party/python:requests_123456789abc" {
		t.Fatalf("tidy = %q (%v)", result, err)
	}
	if after, err := os.ReadFile(central); err != nil || strings.Contains(string(after), "requests_") || !strings.Contains(string(after), "manual") {
		t.Fatalf("tidy should remove only the generated alias: %s (%v)", after, err)
	}
	if err := os.WriteFile(graph, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result, err := run("delete", "requests"); err != nil || result != "deleted requests" || backend.deleted != "requests" {
		t.Fatalf("delete = %q (%v), backend = %q", result, err, backend.deleted)
	}
}
