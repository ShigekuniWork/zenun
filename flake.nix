{
  description = "Zenun development environment";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
    flake-utils.url = "github:numtide/flake-utils";
    git-hooks = {
      url = "github:cachix/git-hooks.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      flake-utils,
      git-hooks,
    }:
    flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
        preCommit = git-hooks.lib.${system}.run {
          src = self;
          package = pkgs.pre-commit;
          hooks = {
            nixfmt = {
              enable = true;
              stages = [ "pre-commit" ];
            };
            cocogitto = {
              enable = true;
              name = "Conventional Commits";
              entry = "${pkgs.lib.getExe pkgs.cocogitto} verify --file";
              stages = [ "commit-msg" ];
              formatter = false;
            };
          };
        };

        bazelVersion = pkgs.lib.trim (builtins.readFile ./.bazelversion);
        bazel =
          assert pkgs.lib.assertMsg (
            pkgs.bazel_9.version == bazelVersion
          ) "Update the Nix Bazel package and .bazelversion together.";
          pkgs.bazel_9;
      in
      nixpkgs.lib.optionalAttrs (builtins.hasAttr system git-hooks.lib) {
        checks.pre-commit = preCommit;

        devShells.default = pkgs.mkShell {
          packages = [
            bazel
            pkgs.buildifier
            pkgs.cocogitto
            pkgs.go
            pkgs.gopls
            pkgs.just
            pkgs.pkg-config
            pkgs.pre-commit
          ]
          ++ preCommit.enabledPackages;

          # Native library discovery uses the Nix compiler and pkg-config setup hooks.
          buildInputs = pkgs.lib.optionals pkgs.stdenv.hostPlatform.isDarwin [ pkgs.darwin.libresolv ];
          shellHook =
            preCommit.shellHook
            + pkgs.lib.optionalString pkgs.stdenv.hostPlatform.isDarwin ''
              # Bazel's sandbox does not inherit the Nix compiler's library search flags.
              export BAZEL_LINKOPTS="-L${pkgs.lib.getLib pkgs.darwin.libresolv}/lib''${BAZEL_LINKOPTS:+:$BAZEL_LINKOPTS}"
            '';
        };

        inherit (preCommit) formatter;
      }
    );
}
