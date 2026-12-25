# OpNix guide

OpNix resolves 1Password references **at runtime**. Nix can expose a path or
placeholder, not the secret value. Never put credentials in Nix expressions,
source files or the Nix store.

These guides describe this checkout. The latest published version at the time
of this update is [v0.12.0](https://github.com/brizzbuzz/opnix/releases/tag/v0.12.0).
See [Unreleased](../CHANGELOG.md#unreleased) before relying on newer features
such as local status, retrieval deadlines and inactive-unit starts. A roadmap
milestone is not a release.

## Capability matrix

| Capability | NixOS | nix-darwin | Home Manager | Standalone CLI |
| --- | --- | --- | --- | --- |
| Entry point | `nixosModules.default` | `darwinModules.default` | `homeManagerModules.default` | `opnix secret` |
| Trigger | systemd at boot | launchd at load | activation | explicit invocation |
| Default output root | `/var/lib/opnix/secrets` | `/usr/local/var/opnix/secrets` | user home | `./secrets` |
| CLI installation | system packages | packages of listed `users` | home packages | flake `packages.<system>.default` |
| Fields, binary files, runtime templates | yes | yes | yes | JSON |
| Managed symlinks / path variables | both, plus defaults and fallback template | both, no global defaults or fallback | neither in declarations | JSON |
| Consumer notification | systemd, per output | none | none | explicit systemd JSON on Linux |
| Remote polling / local watcher | opt-in timer / output directory watcher | neither | neither | no scheduler |
| Local refresh snapshot | not enabled by wrapper | not enabled by wrapper | not enabled by wrapper | opt-in `--status-dir` |

The module columns describe declarative options. External `configFiles` are
separate CLI invocations, not merged with module declarations. Keep their output
paths disjoint. `opnix env` exports fields and static values, not files or
service actions. It does not use the file-refresh timeout or status snapshot.

Supported flake systems: `x86_64-linux`, `aarch64-linux`, `aarch64-darwin`.
Intel Mac users must stay on v0.12.0 or maintain a fork.

## What success means

- A missing token without an environment override skips module retrieval. Boot
  or activation can continue with missing or stale files. The direct CLI fails.
- Retrieval and rendering precede publication. Replacement is atomic **per
  file**, not across files, links, configurations or services. Identical content
  can retain its mtime. Retired files and links are not pruned.
- A systemd ordering dependency does not guarantee readiness. Accepted requests
  do not prove that consumers loaded a change. Unacknowledged changes can cause
  repeat requests on a later refresh. A partial refresh can exit zero.
- Check the [refresh summary](configuration-reference.md#reading-refresh-summaries),
  then verify each consumer. See [failure recovery](configuration-reference.md#what-remains-after-a-failed-refresh)
  and [local status](status.md) for limits.

## Guides

- [Get started](getting-started.md) · [Examples](examples/README.md) · [Configuration reference](configuration-reference.md)
- [Runtime templates](runtime-templates.md) · [Development shells](examples/devshell-env.md)
- [Upgrade and rollback](migration-guide.md) · [Troubleshooting](troubleshooting.md) · [Best practices](best-practices.md)
- [Benchmarks](benchmarks.md) · [Release checklist](release-checklist.md)
