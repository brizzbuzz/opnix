{pkgs}:
pkgs.buildGoModule {
  pname = "opnix";
  version = "0.12.0";
  src = import ./source.nix {inherit pkgs;};
  vendorHash = "sha256-H1v3SmLSrKgIUJInloLrFKTECddhZtBomFyIb8aqFzk=";
  subPackages = ["cmd/opnix"];
}
