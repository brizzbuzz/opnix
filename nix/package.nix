{pkgs}:
pkgs.buildGoModule {
  pname = "opnix";
  version = "0.13.0";
  src = import ./source.nix {inherit pkgs;};
  vendorHash = "sha256-C23NP0d52c2gOd++c9jSyxPDvvofbcvNDGDE1e2YLHU=";
  subPackages = ["cmd/opnix"];
}
