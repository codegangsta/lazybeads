{
  description = "LazyBeads - TUI for managing beads issues";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in
      {
        packages = {
          lazybeads = pkgs.buildGoModule {
            pname = "lazybeads";
            version =
              if self ? shortRev then "0-unstable-${self.shortRev}"
              else "0-dev";
            src = pkgs.lib.fileset.toSource {
              root = ./.;
              fileset = pkgs.lib.fileset.unions [
                ./go.mod
                ./go.sum
                ./main.go
                ./internal
              ];
            };
            vendorHash = "sha256-TctoBYfA/+IA2Rjfyn/hVM+wdU5FCC5lZn/Dk/UBfw4=";
            meta = {
              description = "TUI for managing beads issues, built with Bubble Tea";
              mainProgram = "lazybeads";
            };
          };
          default = self.packages.${system}.lazybeads;
        };

        devShells.default = pkgs.mkShell {
          buildInputs = with pkgs; [
            go
            gopls
          ];
        };
      }
    );
}
