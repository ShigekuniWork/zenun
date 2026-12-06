# Sephirot

Use `seph go` to register Go modules in `third_party/go` and add their packages to Bazel targets.

Open the [dev shell](../README.md#development-setup) and build `seph` once from the repo root.

```sh
bazel build //sephirot/cmd/sephirot:seph
seph go list
```

The dev shell adds the Bazel output directory to `PATH`. The pre-commit hook
rebuilds `seph` when you commit changes to its sources or build configuration.
Run the build command again to try edits before committing.

The `cli` target uses Cobra. Register the module with `go add`, then pass the package’s import path to `go use` from the directory containing the target’s `BUILD.bazel`.

```sh
seph go add github.com/spf13/cobra
(cd sephirot/internal/cli && seph go use github.com/spf13/cobra --target cli)
```

See `seph go --help` for the other commands.

## TypeScript

Use `seph ts` to register npm packages in `third_party/ts/package.json` and
`third_party/ts/pnpm-lock.yaml`. Sephirot runs the Bazel-pinned pnpm to update
both files. The `add` and `update` commands accept an npm package name or
`<name>@<exact-version>`, including scoped names.

```sh
seph ts add zod
seph ts list
```

In the Bazel package with your `ts_project`, run `use` to add the package to the
target's `deps` and link it into the local `node_modules` during the build.
Set `transpiler = "tsc"` on the `ts_project` to emit JavaScript with TypeScript.

```sh
seph ts use zod --target app
seph ts query zod
seph ts remove zod --target app
seph ts delete zod
```

`seph ts update` changes a shared pin. `seph ts tidy` removes unused generated aliases.
