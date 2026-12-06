# Zenun

| Product | What it does | Docs |
| --- | --- | --- |
| Sephirot | Manages Go and TypeScript dependencies for Bazel. | [README](sephirot/README.md) |

## Development setup

With Nix flakes enabled, open the dev shell from the repo root.

```sh
nix develop
```

The shell provides the development tools and installs the Git hooks.

If Nix needs files Git isn't tracking yet, use `nix develop path:.`.
