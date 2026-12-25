# Troubleshooting OpNix

## First checks

Identify the invoking account and configuration. Check the latest **attempt**,
not just the service's active state. Never print tokens, output contents, raw
configuration, hashes or environment dumps in a support request.

| Platform | Where to look |
| --- | --- |
| NixOS | `systemctl status opnix-secrets.service` and `sudo journalctl -u opnix-secrets.service -n 50`. A successful oneshot may remain active after exit. |
| nix-darwin | `sudo launchctl print system/org.nixos.opnix-secrets` and `/var/log/opnix-secrets.log`. An idle job after successful retrieval is normal. |
| Home Manager | Read activation stderr. A later activation step can succeed despite a skipped refresh. |
| CLI | Read stderr and the exit status. With recording enabled, use `opnix status --status-dir DIR --format json --max-age 24h` as the same account. |

The [snapshot](status.md) is not a live health probe. A readable stale or
failed report exits zero. `never` means no recorded attempt. Module wrappers
do not enable it. A recording warning may leave an older snapshot.

## Interpret the result

| Symptom | Next step |
| --- | --- |
| Missing token / skipped | Check the configured path and account. No retrieval took place. Wrappers can exit 0; direct CLI exits 1. |
| Exit 65 / `failure=reference` | Check vault access, reference spelling, encoding, section and field versus file kind. Resolve ambiguous titles with IDs. Restore a retired field if an older generation still needs it. |
| Exit 75 / `failure=rate_limit` | Wait for the provider reset window. Do not loop manual restarts. |
| `failure=lock_timeout` | Another refresh held the same account's lock for 30 seconds. Wait and retry. Never unlink the lock to unblock a process. |
| `failure=lock` | Check account home or system lock directory ownership, permissions and filesystem locking support. See [lock paths](configuration-reference.md#concurrent-refreshes-and-timeouts). |
| `failure=timeout` | Check provider connectivity, DNS, proxy configuration and batch size. Retry with a larger budget if appropriate. Late provider results are discarded. |
| `failure=configuration` or `processing` | Check input JSON, path expansions, ownership, aliases, conflicting unit policies and template markers. Inspect private diagnostics locally. |
| `failure=publication` | Some outputs may have changed. Fix permissions, space or link conflicts; rerun the full configuration before reloading consumers. |
| `refresh=partial` or `failure=systemd` | Files may already be current. Inspect counters, unit health and change state, then retry. Partial can exit zero. |
| `refresh=complete` but stale application | Verify the configured path, latest attempt and application state. A nonblocking request can be accepted but fail later. |

On NixOS the boot service excludes exits 65 and 75 from automatic restarts.
Other failures use a 15-minute restart delay and a limit of two starts per
hour. A poll waits for its next interval. Check the timer and watcher separately:

```sh
systemctl status opnix-secrets-poll.timer opnix-secrets-watcher.path
sudo journalctl -u opnix-secrets-poll.service -u opnix-secrets-restart.service -n 50
```

A watcher restoration failure can leave it inactive. Confirm it was enabled
and active before the poll. The watcher observes local directory changes,
not remote rotations. On macOS launchd retries nonzero exits, not a
missing-token skip. See [platform refresh commands](getting-started.md#4-refresh-and-verify).

## Token or authentication failures

A nonempty `OP_SERVICE_ACCOUNT_TOKEN` in the process overrides the file. Check
whether an override is set without printing it. Check the file as the account
that runs retrieval, not as the downstream consumer:

```sh
# System token
sudo test -s /etc/opnix-token
sudo ls -ld /etc/opnix-token
# Private token, if configured
test -r "$HOME/.config/opnix/token" && test -s "$HOME/.config/opnix/token"
```

Empty or unreadable files are errors. Verify the account has access to the
required vault and is not revoked. Use `sudo opnix token set` for the system
default or `opnix token set --path "$HOME/.config/opnix/token"` for a private
user file. Avoid terminal recording. If credentials were exposed, revoke or
rotate them, review access and rotate affected downstream secrets. Removing
the local file alone does not revoke access.

## Missing, stale or inaccessible outputs

Retrieval and rendering failures leave previous files in place; a first run may
leave none. Later write failures can leave mixed versions. Unchanged content
can retain its mtime. Removed declarations do not prune files or managed links.

- Check the actual `secretPaths` or `templatePaths` destination. For standalone
  JSON, confirm `--output` and the working directory. Check the consumer's
  runtime namespace, including service sandbox restrictions.
- Inspect parent traversal permissions and file ownership without displaying
  contents, e.g. `sudo -u caddy test -r /var/lib/opnix/secrets/caddy/site.key`.
  The writer needs directory create and rename access. Fix declarations rather
  than recursively changing modes or granting access to the provider token.
- Resolve dangling symlinks, hard-link aliases, special files and overlapping
  paths. See the [upgrade guide](migration-guide.md) before relocating outputs.
- Fix the cause and retry the whole configuration. Check every required file
  and the application separately. Never assume automatic rollback.

## Service integration

On NixOS inspect `systemctl show app.service -p After -p Wants -p ActiveState -p Result`
and the unit journal. Check for cycles in additional ordering edges.
`After` and `Wants` order the attempt, not successful file creation. Global
service lists only affect ordering. Declare change actions on the relevant
output, and ensure the application supports the chosen reload or signal.

Normally stopped units stay stopped unless `startOnChange` is enabled. Failed
or dependency-blocked units can receive a recovery start with unchanged files.
Check [summary counters](configuration-reference.md#reading-refresh-summaries):
failed probes, rejected dispatch or a failed save can cause repeat requests.
A subsequent refresh, not a background queue, performs retries. If dispatch
was accepted but the application failed later, investigate the application
before requesting another action. nix-darwin and Home Manager do not manage
consumer jobs.

### Issue: Invalid Change State

If OpNix reports `failure=invalid_change_state`, it could not load the configured `systemdIntegration.changeDetection.hashFile`. Invalid JSON, a missing or null `hashes` map, and incomplete entries are not treated as empty history. Secret files may already have been published before this error; check consumers separately.

1. Pause scheduled refreshes and confirm the configured location (default `/var/lib/opnix/secret-hashes.json`). Keep the file private: it contains paths and digests. Do not paste its contents into logs or tickets.
2. Check ownership and permissions. The service needs a readable state file and permission to create and rename files in its directory. For a symlink, check the target. Fix access errors rather than resetting history.
3. For corrupt state, keep a protected copy and restore a trusted, current backup with mode `0600`. If no reliable backup exists, move the corrupt file aside so the configured path is absent, not an empty file or a dangling link. **A fresh history treats all tracked outputs as changed** and can trigger service actions.
4. Retry the refresh, verify the affected services have loaded the intended values, then resume scheduling.

## Reporting a problem

Include the package revision, platform, invocation type, exit code, sanitized
summary counters and a minimal reproduction with synthetic references. Review
logs locally and redact sensitive identifiers. For problems after reverting a
generation, see [reference migrations](migration-guide.md#secret-reference-migrations-and-rollback-safety).
