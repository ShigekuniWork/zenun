# Sephirot

Use `seph` to register Go modules in `third_party/go` and add their packages to Bazel targets.

Open the [dev shell](../README.md#development-setup) and list the registered modules from the repo root.

```sh
bazel run //sephirot/cmd/sephirot:seph -- go list
```

The `cli` target uses Cobra. Register the module with `go add`, then pass the package’s import path to `go use` from the directory containing the target’s `BUILD.bazel`.

```sh
bazel run //sephirot/cmd/sephirot:seph -- go add github.com/spf13/cobra
cd sephirot/internal/cli
bazel run //sephirot/cmd/sephirot:seph -- go use github.com/spf13/cobra --target cli
```

See `bazel run //sephirot/cmd/sephirot:seph -- go --help` for the other commands.
