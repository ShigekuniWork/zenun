package golang

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/languages/golang/gomod"
)

func registryFixture(t *testing.T) (*bazel.Workspace, *registry) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, goPackage), 0700); err != nil {
		t.Fatal(err)
	}
	for path, source := range map[string]string{
		"MODULE.bazel": "module(name = \"fixture\")\n",
		registryName: `
go_deps = use_extension("@gazelle//:extensions.bzl", "go_deps")
go_deps.module(path = "example.com/entry", version = "v1.0.0", sum = "h1:old")
go_deps.module(path = "example.com/other", version = "v1.0.0", sum = "h1:other")
go_deps.module(path = "example.com/indirect", version = "v1.0.0", sum = "h1:indirect", indirect = True)
go_deps.gazelle_override(path = "example.com/entry", build_file_generation = "on")
use_repo(go_deps, "com_example_other", old_name = "com_example_entry")
`,
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("BUILD_WORKING_DIRECTORY", root)
	w, err := bazel.Open()
	if err != nil {
		t.Fatal(err)
	}
	reg, err := readRegistry(w)
	if err != nil {
		t.Fatal(err)
	}
	return w, reg
}

func TestPlanDeleteDemotesRequiredModule(t *testing.T) {
	w, reg := registryFixture(t)
	const path = "example.com/entry"
	edit, err := reg.planDelete(path, reg.pins[path], map[string]bool{path: true})
	if err != nil {
		t.Fatal(err)
	}
	before, err := readRegistry(w)
	if err != nil || before.pins[path].Indirect {
		t.Fatalf("planning changed the file: %v", err)
	}
	if err := edit.Save(); err != nil {
		t.Fatal(err)
	}
	after, err := readRegistry(w)
	if err != nil {
		t.Fatal(err)
	}
	if !after.pins[path].Indirect || after.extension.ApparentRepo("com_example_entry") != "" ||
		after.extension.ApparentRepo("com_example_other") != "com_example_other" || len(after.overrideCalls(path)) != 1 {
		t.Fatalf("unexpected registry: %+v", after)
	}
}

func TestPlanDeleteAndTidyRemoveOnlySelectedTags(t *testing.T) {
	w, reg := registryFixture(t)
	const entry = "example.com/entry"
	const indirect = "example.com/indirect"
	if _, err := reg.planDelete(indirect, reg.pins[indirect], map[string]bool{indirect: true}); err == nil {
		t.Fatal("deleted a required indirect module")
	}
	edit, err := reg.planDelete(entry, reg.pins[entry], nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := edit.Save(); err != nil {
		t.Fatal(err)
	}
	reg, err = readRegistry(w)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := reg.pins[entry]; exists || len(reg.overrideCalls(entry)) != 0 {
		t.Fatalf("deleted module or override survived: %+v", reg)
	}
	if plan := reg.planTidy(map[string]bool{indirect: true}); plan.Save != nil {
		t.Fatal("tidy should keep reachable indirect pin")
	}
	plan := reg.planTidy(nil)
	if !slices.Equal(plan.Results, []string{"removed indirect example.com/indirect@v1.0.0"}) {
		t.Fatalf("tidy plan: %v", plan.Results)
	}
	if err := plan.Save(); err != nil {
		t.Fatal(err)
	}
	entries, err := (Backend{}).List(w)
	if err != nil || len(entries) != 1 || entries[0].Reference != "example.com/other" || entries[0].Indirect {
		t.Fatalf("list after tidy = %v (%v)", entries, err)
	}
}

func TestApplyGraphUpdatesVersionAndChecksumWithoutChangingDirectness(t *testing.T) {
	w, reg := registryFixture(t)
	const path = "example.com/entry"
	err := reg.applyGraph(path, []gomod.Module{
		{Path: path, Version: "v1.1.0", Sum: "h1:new"},
		{Path: "example.com/new", Version: "v1.2.0", Sum: "h1:new-indirect"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.file.Save(); err != nil {
		t.Fatal(err)
	}
	after, err := readRegistry(w)
	if err != nil {
		t.Fatal(err)
	}
	if pin := after.pins[path]; pin.Version != "v1.1.0" || pin.Sum != "h1:new" || pin.Indirect {
		t.Fatalf("updated pin: %+v", pin)
	}
	if pin := after.pins["example.com/new"]; !pin.Indirect || !strings.HasPrefix(pin.Sum, "h1:") {
		t.Fatalf("new indirect pin: %+v", pin)
	}
}
