{
  description = "Patchwork - Cross-platform CLI tool to manage package updates";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      supportedSystems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forAllSystems =
        f:
        nixpkgs.lib.genAttrs supportedSystems (
          system:
          let
            pkgs = import nixpkgs { inherit system; };
            go = pkgs.go_1_27;
            buildGoModule = pkgs.buildGo127Module;
          in
          f {
            inherit
              pkgs
              go
              buildGoModule
              ;
          }
        );
    in
    {
      packages = forAllSystems (
        { pkgs, buildGoModule, ... }:
        let
          version = "0.4.0";
          pw = buildGoModule {
            pname = "pw";
            inherit version;
            src = pkgs.lib.fileset.toSource {
              root = ./.;
              fileset = pkgs.lib.fileset.unions [
                ./go.mod
                ./go.sum
                ./main.go
                ./cmd
                ./internal
              ];
            };

            vendorHash = "sha256-senbhCHNhX66J00p6JzZjY4Hk6N3neGELRGwpDfhCGI=";

            subPackages = [ "cmd/pw" ];

            env.CGO_ENABLED = 0;

            ldflags = [
              "-s"
              "-w"
              "-X github.com/karan-banwasi/patchwork/cmd.version=v${version}"
            ];

            nativeBuildInputs = [ pkgs.installShellFiles ];

            preCheck = ''
              export HOME="$TMPDIR"
            '';

            # Run internal unit & golden fixture tests inside the hermetic sandbox alongside cmd/pw.
            # Script tests under cmd/ that invoke /usr/bin/env bash run in the Nix devShell CI job.
            postCheck = ''
              go test ./internal/...
            '';

            postInstall = pkgs.lib.optionalString (pkgs.stdenv.buildPlatform.canExecute pkgs.stdenv.hostPlatform) ''
              installShellCompletion --cmd pw \
                --bash <($out/bin/pw completion bash) \
                --zsh <($out/bin/pw completion zsh) \
                --fish <($out/bin/pw completion fish)
            '';

            meta = {
              description = "Cross-platform CLI tool to check and manage package updates across multiple package managers";
              homepage = "https://github.com/karan-banwasi/Patchwork";
              changelog = "https://github.com/karan-banwasi/Patchwork/releases/tag/v${version}";
              license = pkgs.lib.licenses.mit;
              mainProgram = "pw";
            };
          };
        in
        {
          inherit pw;
          default = pw;
        }
      );

      devShells = forAllSystems (
        { pkgs, go, ... }:
        {
          default = pkgs.mkShell {
            packages = [
              go
              pkgs.golangci-lint
              pkgs.gopls
              pkgs.goreleaser
              pkgs.govulncheck
              pkgs.jq
            ];

            shellHook = ''
              echo "=== Patchwork Dev Shell ==="
              echo "Go:            $(go version)"
              echo "golangci-lint: $(golangci-lint --version | head -n 1)"
              echo "Nix:           $(nix --version 2>/dev/null || echo 'Nix available')"
            '';
          };
        }
      );
    };
}
