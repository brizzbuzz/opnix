# Release readiness checklist

Use this on a specific candidate commit. Record the SHA, tool versions, results,
skips and platform gaps in the review. A passing checklist is not authorization
to tag, publish, deploy or activate anything.

## Scope and metadata

- [ ] Compare the candidate with the previous published tag, not just the
  previous merge. Confirm the intended fixes are present and separate proposals
  from shipped behavior. Review the [platform matrix](README.md#capability-matrix)
  and [migration notes](migration-guide.md), especially removed platforms,
  path restrictions, service defaults and downgrade handling.
- [ ] Agree on a version before release. In the release change, align
  `nix/package.nix`, the prospective tag and a dated [changelog](../CHANGELOG.md)
  section. Do not publish the development tree under an existing release number.
  Review generated notes against the migration guide; commit subjects alone
  may omit breaking changes.
- [ ] Review `go.mod`, `go.sum` and `flake.lock`. Verify the default package
  and overlay evaluate to the same derivation per supported system, with the
  expected version and vendor hash. Do not silently update locks.

```sh
nix eval --impure --json --expr '
  let f = builtins.getFlake (toString ./.);
  in builtins.mapAttrs (system: entries: let
    package = entries.default;
    overlay = (import f.inputs.nixpkgs {
      inherit system;
      overlays = [ f.overlays.default ];
    }).opnix;
  in assert package.drvPath == overlay.drvPath; {
    inherit (package) version vendorHash;
  }) f.packages'
```

This inspection uses the local checkout. Keep the actual flake checks pure.
For a dependency change, rebuild the vendored modules and package and compare
the vendor output's recursive SHA-256 with the declared hash. Never accept a
new hash without reviewing the dependency diff.

## Tests and platform evidence

- [ ] Use an unprivileged, clean environment without credentials or shell
  tracing. Run the following from the repository root. Use the pinned dev
  shell if needed. The flake checks include formatting, lint, package,
  module evaluation and fake wrapper tests.

```sh
unset OP_SERVICE_ACCOUNT_TOKEN OPNIX_ENV_CONFIG OPNIX_ENV_CONFIG_JSON
go version
go test ./... -count=1
go test -shuffle=on ./... -count=2 -v
go test -race ./... -count=1
go vet ./...
git diff --check
nix flake check --no-update-lock-file
nix flake check --all-systems --no-build --no-update-lock-file
nix build .#default --no-link --no-update-lock-file
```

- [ ] Inspect skipped tests. The plain Go run skips `TestModuleSecretPaths`;
  the Nix module checks supply its fixtures. Permission and group tests depend
  on the host. Check the CLI rotation, rejected dispatch, recovery, timeout,
  redaction and exact wrapper argument tests. For performance claims, rerun
  the [benchmark](benchmarks.md) on comparable hardware.
- [ ] Record actual green CI on the candidate, not an earlier PR. List native
  build/test results separately for x86-64 Linux, ARM64 Linux and Apple silicon
  macOS. The Ubuntu workflow covers its runner only. All-system evaluation is
  **not** native execution. Fake systemctl, Home Manager and Darwin module
  fixtures do not establish live service, activation or provider behavior.
  Explicitly review any untested platform with the maintainer.

## Packaged CLI smoke test

- [ ] Run in a private shell using only synthetic data. No provider lookup,
  system token write or service action is needed. The dummy token is never
  passed to a provider. The temporary directory contains only test data.

```sh
(
  set -eu
  unset OP_SERVICE_ACCOUNT_TOKEN OPNIX_ENV_CONFIG OPNIX_ENV_CONFIG_JSON
  pkg=$(nix build .#default --no-link --print-out-paths --no-update-lock-file)
  cli="$pkg/bin/opnix"
  scratch=$(mktemp -d)
  "$cli" --help
  "$cli" token set --help
  "$cli" secret --help
  "$cli" env --help
  "$cli" status --help
  printf '%s\n' synthetic | "$cli" token set --path "$scratch/token"
  test -s "$scratch/token"
  "$cli" env --config-json '{"vars":[{"name":"MODE","value":"test"}]}' --format json
  "$cli" status --status-dir "$scratch/status" --format json --max-age 24h
  test ! -e "$scratch/status"
)
```

- [ ] Expect the static value `test` and a readable `never` report. Verify
  help against examples, including subcommand order and option names. Evaluate
  the example modules with synthetic references and check the resulting paths.
  Do not run deployment commands from the guides as a release check.
- [ ] Review outstanding issues, recovery steps and rollback references. Check
  the working tree, signed commit and review status. Stop for release approval.
