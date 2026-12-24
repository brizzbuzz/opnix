# Dependency maintenance

Dependabot proposes weekly updates for direct Go modules and GitHub Actions.
Review each PR; this configuration does not enable automatic merging.

- **Go:** inspect release notes, the Go minimum and indirect changes. Dependabot
  does not update the Nix vendor hash. For a vendor change, temporarily set
  `vendorHash = pkgs.lib.fakeHash;` in `nix/package.nix`, run
  `nix build --no-link .#default.goModules`, and replace the placeholder with
  the reported hash after checking the module changes. Include the real hash
  in the PR before merging. Run `go mod verify` and `go test ./... -count=1`.
- **Actions:** verify each SHA against its upstream release, check the version
  comment and review changes in permissions, inputs and runner requirements.
  Keep full commit pins.
- **Flake inputs:** the weekly and manual runs show a candidate lock diff in
  the Actions log without modifying the checkout. A changed revision can be
  older than the current pin. Check the actual packaged compiler with
  `nix eval --raw .#default.go.version` before and after any proposed update.
  Refresh only the intended input, for example `nix flake update nixpkgs`,
  and review the diff in a separate PR.

Run `nix flake check --no-update-lock-file` before merging.

## Reading the vulnerability scan

The Dependency maintenance workflow scans on Mondays, on manual runs, and
on PRs changing the workflow, Go module files or flake lock. It uses the
locked nixpkgs Go toolchain and scanner, not a provider account. To reproduce:

```sh
GOTOOLCHAIN=local nix shell --inputs-from . nixpkgs#go nixpkgs#govulncheck \
  -c govulncheck -show verbose ./...
```

- **Exit 0:** no reachable findings for this build. Imported packages or
  modules with advisories alone are not proof of a reachable call.
- **Exit 3:** inspect the reported call paths and fixed versions. Update
  the affected dependency or compiler and rerun the scan.
- **Other failure:** the scan is incomplete, not clean. Check database
  availability, module downloads and toolchain errors before retrying.

The hosted scan covers Linux x86-64 Go source. It does not establish coverage
of other platforms or the SDK's embedded WebAssembly runtime.
