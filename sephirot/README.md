# Sephirot

Use `just seph go` to register Go modules in `third_party/go` and add their packages to Bazel targets.

Open the [dev shell](../README.md#development-setup) from the repo root, then enter `sephirot`.

```sh
cd sephirot
just seph go list
```

The `cli` target uses Cobra. Register the module with `go add`, then pass the package’s import path to `go use` from the directory containing the target’s `BUILD.bazel`.

```sh
just seph go add github.com/spf13/cobra
(cd internal/cli && just seph go use github.com/spf13/cobra --target cli)
```

See `just seph go --help` for the other commands.

## TypeScript

Use `just seph ts` to register npm packages in `third_party/ts/package.json` and
`third_party/ts/pnpm-lock.yaml`. Sephirot runs the Bazel-pinned pnpm to update
both files. The `add` and `update` commands accept an npm package name or
`<name>@<exact-version>`, including scoped names.

```sh
just seph ts add zod
just seph ts list
```

In the Bazel package with your `ts_project`, run `use` to add the package to the
target's `deps` and link it into the local `node_modules` during the build.
Set `transpiler = "tsc"` on the `ts_project` to emit JavaScript with TypeScript.
For a Bazel package outside `sephirot`, use `just --justfile /path/to/zenun/sephirot/justfile seph` from that package directory.

```sh
just seph ts use zod --target app
just seph ts query zod
just seph ts remove zod --target app
just seph ts delete zod
```

`just seph ts update` changes a shared pin. `just seph ts tidy` removes unused generated aliases.
