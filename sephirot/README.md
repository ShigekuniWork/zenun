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

## TypeScript

Use `seph ts` to register npm packages in `third_party/ts/package.json` and
`third_party/ts/pnpm-lock.yaml`. Sephirot runs the Bazel-pinned pnpm to update
both files. The `add` and `update` commands accept an npm package name or
`<name>@<exact-version>`, including scoped names.

```sh
bazel run //sephirot/cmd/sephirot:seph -- ts add zod
bazel run //sephirot/cmd/sephirot:seph -- ts list
```

In the Bazel package with your `ts_project`, run `use` to add the package to the
target's `deps` and link it into the local `node_modules` during the build.
Set `transpiler = "tsc"` on the `ts_project` to emit JavaScript with TypeScript.

```sh
bazel run //sephirot/cmd/sephirot:seph -- ts use zod --target app
bazel run //sephirot/cmd/sephirot:seph -- ts query zod
bazel run //sephirot/cmd/sephirot:seph -- ts remove zod --target app
bazel run //sephirot/cmd/sephirot:seph -- ts delete zod
```

`ts update` changes a shared pin. `ts tidy` removes unused generated aliases.
