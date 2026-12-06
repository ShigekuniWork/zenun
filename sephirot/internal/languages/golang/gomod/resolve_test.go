package gomod

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestConstrainedVersion(t *testing.T) {
	const path = "example.com/shared"
	for _, tc := range []struct {
		name, selected, pinned, bazel, want, failure string
		indirect, updating                           bool
	}{
		{name: "add rejects indirect upgrade", selected: "v1.2.0", pinned: "v1.1.0", indirect: true, failure: "pinned at v1.1.0"},
		{name: "update upgrades an indirect pin", selected: "v1.2.0", pinned: "v1.1.0", indirect: true, updating: true, want: "v1.2.0"},
		{name: "update protects another direct pin", selected: "v1.2.0", pinned: "v1.1.0", updating: true, failure: "pinned at v1.1.0"},
		{name: "preserves higher pin", selected: "v1.1.0", pinned: "v1.3.0", want: "v1.3.0"},
		{name: "preserves Bazel version", selected: "v1.1.0", bazel: "v1.2.0", want: "v1.2.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			existing := map[string]Pin{}
			if tc.pinned != "" {
				existing[path] = Pin{Version: tc.pinned, Indirect: tc.indirect}
			}
			got, err := constrainedVersion(Module{Path: path, Version: tc.selected}, existing, map[string]string{path: tc.bazel}, "example.com/requested", "v1.0.0", tc.updating)
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("expected %q, got %v", tc.failure, err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("version = %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestReachableResolvesAgainAtPinnedVersion(t *testing.T) {
	calls := 0
	var dir string
	runGo := func(args ...string) ([]byte, error) {
		dir = args[1]
		calls++
		switch calls {
		case 1:
			return nil, nil
		case 2:
			if !slices.Equal(args[2:], []string{"mod", "edit", "-require=example.com/root@v1.0.0"}) {
				t.Fatalf("first roots: %q", args)
			}
			return nil, nil
		case 3:
			return []byte("{\"Path\":\"example.com/root\",\"Version\":\"v1.0.0\"}\n{\"Path\":\"example.com/shared\",\"Version\":\"v1.1.0\"}"), nil
		case 4:
			if !slices.Equal(args[2:], []string{"mod", "edit", "-require=example.com/shared@v1.2.0"}) {
				t.Fatalf("version floor: %q", args)
			}
			return nil, nil
		case 5:
			return []byte("{\"Path\":\"example.com/root\",\"Version\":\"v1.0.0\"}\n{\"Path\":\"example.com/shared\",\"Version\":\"v1.2.0\"}\n{\"Path\":\"example.com/new\",\"Version\":\"v1.0.0\"}"), nil
		default:
			return nil, fmt.Errorf("unexpected SDK call: %q", args)
		}
	}
	graph, err := Reachable(runGo, map[string]Pin{
		"example.com/root":     {Version: "v1.0.0"},
		"example.com/shared":   {Version: "v1.2.0", Indirect: true},
		"example.com/excluded": {Version: "v1.1.0"},
	}, nil, nil, "example.com/excluded")
	if err != nil || len(graph) != 3 || graph[0].Path != "example.com/new" || calls != 5 {
		t.Fatalf("graph = %+v, calls = %d, err = %v", graph, calls, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("scratch directory still present: %v", err)
	}
}

func TestUpdateDownloadsChangedChecksums(t *testing.T) {
	runGo := func(args ...string) ([]byte, error) {
		switch strings.Join(args[2:], " ") {
		case "mod init seph.invalid/resolver", "mod edit -require=example.com/root@v1.1.0":
			return nil, nil
		case "list -m -json example.com/root@latest", "list -mod=mod -m -json all":
			return []byte(`{"Path":"example.com/root","Version":"v1.1.0"}`), nil
		case "mod download -json example.com/root@v1.1.0":
			return []byte(`{"Path":"example.com/root","Version":"v1.1.0","Sum":"h1:new"}`), nil
		default:
			return nil, fmt.Errorf("unexpected SDK call: %q", args)
		}
	}
	version, graph, err := Update(runGo, map[string]Pin{"example.com/root": {Version: "v1.0.0", Sum: "h1:old"}}, nil, "example.com/root", "latest")
	if err != nil || version != "v1.1.0" || len(graph) != 1 || graph[0].Sum != "h1:new" {
		t.Fatalf("version = %q, graph = %+v, err = %v", version, graph, err)
	}
}
