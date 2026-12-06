package bazel

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bazelbuild/buildtools/build"
)

func TestExtensionEditsWithNamedImports(t *testing.T) {
	path := filepath.Join(t.TempDir(), "MODULE.bazel")
	source := `
maven = use_extension("@rules_jvm_external//:extensions.bzl", "maven")
maven.install(name = "existing")
use_repo(maven, existing_alias = "existing")
`
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := ReadFile(path, build.ParseModule)
	if err != nil {
		t.Fatal(err)
	}
	ext, err := ReadExtension(file, "maven")
	if err != nil {
		t.Fatal(err)
	}
	ext.AppendTag("install", Keyword("name", String("central")))
	for i := 0; i < 2; i++ {
		if err := ext.ImportRepo("central"); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Save(); err != nil {
		t.Fatal(err)
	}
	file, err = ReadFile(path, build.ParseModule)
	if err != nil {
		t.Fatal(err)
	}
	ext, err = ReadExtension(file, "maven")
	if err != nil {
		t.Fatal(err)
	}
	if got := ext.ApparentRepo("existing"); got != "existing_alias" {
		t.Fatalf("named import = %q", got)
	}
	if got := ext.ApparentRepo("central"); got != "central" {
		t.Fatalf("new import = %q", got)
	}
	if args := ext.useRepo.List; len(args) != 3 || StringValue(args[1]) != "central" {
		t.Fatalf("expected one positional import before the named import, got %v", args)
	}
	if got := len(ext.Tags("install")); got != 2 {
		t.Fatalf("install tags = %d", got)
	}
}

func TestUnimportRepoRemovesOriginalAndNamedImports(t *testing.T) {
	tree, err := build.ParseModule("MODULE.bazel", []byte(`
ext = use_extension("@example//:extensions.bzl", "demo")
use_repo(ext, "drop")
use_repo(ext, "keep", extra = "drop", other = "other_repo")
`))
	if err != nil {
		t.Fatal(err)
	}
	f := &File{AST: tree}
	ext, err := ReadExtension(f, "demo")
	if err != nil {
		t.Fatal(err)
	}
	ext.UnimportRepo("drop")
	if len(f.AST.Stmt) != 2 || len(ext.useRepo.List) != 3 || ext.ApparentRepo("drop") != "" || ext.ApparentRepo("other_repo") != "other" {
		t.Fatalf("unexpected imports: %s", build.FormatWithoutRewriting(tree))
	}
	if err := ext.ImportRepo("next"); err != nil || ext.ApparentRepo("next") != "next" {
		t.Fatalf("reuse remaining import call: %v", err)
	}
}
