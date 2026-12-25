# Upgrading OpNix

## From v0.12.0 to the development branch

These changes are in the checkout, **not** in the published v0.12.0 binary.
Review the [changelog](../CHANGELOG.md#unreleased) and pin the module and CLI
together. Do not mix wrappers that pass `--timeout` with an older binary.
Check for manual package overrides, especially on NixOS where the module
installs a low-priority copy.

### Review before switching

1. **Platforms.** The flake no longer builds `x86_64-darwin`. Keep Intel Macs
   on `github:brizzbuzz/opnix/v0.12.0` or maintain a separate fork. Use the
   [capability matrix](README.md#capability-matrix) for other platforms.
2. **Destination safety.** Identify all aliases. Replace hard-linked output
   aliases with symbolic links before upgrading. The primary file must have
   one hard link. Ordinary secrets may use a final symlink to an existing
   regular file; templates may not. Fix dangling links, special files and
   parent/child conflicts. Reserve managed symlink slots exclusively for
   OpNix. Grant create and rename access in trusted parent directories.
3. **Paths.** NixOS and nix-darwin now include the output directory in
   `secretPaths` for relative destinations. Remove any extra prefix or
   substitution in consumers. This does not move existing files. On NixOS
   an omitted path keeps the key even with `pathTemplate` configured;
   [opt in explicitly](configuration-reference.md#pathtemplate) to move it.
   Keep old files until all consumers migrate, then retire them manually.
4. **Service declarations.** Check combined `after` edges for cycles. Use a
   consistent signal or restart/reload policy per unit, including aliases.
   Do not mix signals with restart/reload across declarations. All declarations
   must agree on `startOnChange`; simple lists count as false. Restart wins
   over reload for shared changed outputs. Zero `maxRetries` now means one
   attempt; remove subscriptions to disable dispatch. Negative values fail.
5. **Change state.** Preserve valid history in a trusted writable directory.
   The file is tightened to `0600`. Missing history can repeat actions;
   malformed history now [requires recovery](troubleshooting.md#issue-invalid-change-state).
   Finish pending retries before downgrading to a reader that ignores `pending`.
6. **Timing and automation.** A competing same-account refresh can now fail
   after 30 seconds. Provider work has a five-minute cooperative deadline.
   Increase `timeout` for slow configurations or set `timeout = "0";` to
   restore unlimited retrieval. Review watcher and poll exits, redacted
   summaries and scripts that inferred freshness from mtime or exit zero.
   Status recording is opt-in, not automatic.
7. **Tokens.** Use `opnix token set --path FILE`, with a regular destination.
   Replacements start private and owned by the caller. Review inherited
   `OP_SERVICE_ACCOUNT_TOKEN` overrides. Home Manager now runs later steps
   after a missing-token skip; those steps must tolerate absent or old files.

## Moving from external JSON to declarations

Use `configFiles = [ ./secrets.json ];`, not the old singular `configFile`.
To migrate incrementally, move one entry at a time and remove its old definition
in the same change. Separate invocations do not check each other for conflicts.
Keep the explicit path, kind, permissions and ownership. For example:

```json
{"secrets":[{"path":"database/password","reference":"op://Example/Database/password","mode":"0600"}]}
```

Equivalent root-owned NixOS declaration with the same output root:

```nix
{
  services.onepassword-secrets = {
    enable = true;
    secrets.databasePassword = {
      path = "database/password";
      reference = "op://Example/Database/password";
      mode = "0600";
    };
  };
}
```

Use camelCase keys, not path-like attribute names. Update consumers to use
`config.services.onepassword-secrets.secretPaths.databasePassword`. Home
Manager uses the `programs` namespace and resolves relative paths below home.
Keep template sources and their templates in one configuration.

## Before and after activation

Build without switching first. Review any output path or unit changes. Test on
a non-production host using synthetic values. After activation, verify the
refresh summary for each configuration, permissions, consumer health and a
second unchanged refresh. A successful request is not a completed application
reload. See [troubleshooting](troubleshooting.md) for retries.

A generation rollback restores configuration, **not** files, service state or
provider values. `rollbackOnFailure` has no effect. Restore compatible module
and package revisions together, re-run retrieval and verify consumers.

## Secret Reference Migrations and Rollback Safety

NixOS generations retain OpNix configuration, including each `op://` reference,
but secret values remain in 1Password and are resolved when
`opnix-secrets.service` runs. Deleting or renaming a referenced field can
therefore break an older generation even though the generation itself remains
available for rollback.

Use an overlap window whenever a reference changes:

1. Create and populate the replacement field in 1Password.
2. Update the Nix configuration to use the replacement reference.
3. Build and test the new generation before switching to it.
4. Verify `opnix-secrets.service` and its recent journal entries after the switch.
5. Keep the old field available while any retained generation may still be used
   as a rollback target.
6. Remove the old field only after that rollback window has closed.

For example, keep `op://Example/Service/old-field` available while deploying a
generation that uses `op://Example/Service/new-field`. Do not copy secret values
into the Nix store to make generations self-contained.

```bash
# Build without activating the generation
nix build .#nixosConfigurations.HOST.config.system.build.toplevel

# Test, then activate the generation
sudo nixos-rebuild test --flake .#HOST
sudo nixos-rebuild switch --flake .#HOST

# Verify without printing secret contents
sudo systemctl status opnix-secrets.service
sudo journalctl -u opnix-secrets.service --since "15 minutes ago"
sudo find /var/lib/opnix/secrets -type f -exec ls -la {} \;
```

If an older generation fails with exit code `65`, restore its retired field in
1Password, restart `opnix-secrets.service`, and retain the field until that
generation is no longer a rollback target. OpNix resolves all references before
writing files, so a reference-resolution failure leaves existing secret files
unchanged.
