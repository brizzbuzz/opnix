# Local refresh status

Status recording is opt-in. Give each configuration and output scope a separate, stable directory, and run both commands as the same user:

```sh
opnix secret --config secrets.json --status-dir "$HOME/.local/state/opnix/app"
opnix status --status-dir "$HOME/.local/state/opnix/app"
opnix status --status-dir "$HOME/.local/state/opnix/app" --format json --max-age 24h
```

## Storage and retention

- The directory identifies the scope. Use a dedicated location under trusted parents, separate from tokens, outputs, managed links and systemd change state. Do not share it across configurations or concurrent writers.
- Only `secret --status-dir` writes a record. Missing directories are created with mode `0700`. The scope directory must be private and owned by the invoking user. The only retained file is `refresh.json`, an owner-only regular file replaced atomically. Symlinks at either final location and multiply linked records are refused.
- Keep one snapshot indefinitely, not a history. It contains a version, UTC completion times, outcome and pending count. It contains no paths, unit names, provider references, digests, tokens or error text. Remove the record to forget the scope. Stop passing the option to stop recording.
- A recording failure warns without changing the refresh exit code or silently resetting corrupt history. A crash or failed save can leave an older snapshot. Only invocations using the option that acquired the [refresh lock](configuration-reference.md#concurrent-refreshes-and-timeouts) and finished are recorded. Lock failures, existing module wrappers and skips before the CLI runs are not tracked.

## Interpreting status

`lastAttempt` is when the most recent recorded invocation finished. Only `complete` advances `lastSuccess`. A `partial` outcome can have exit code 0. A token access failure is `skipped`; other errors are `failed`. The pending count describes known unacknowledged actions from the last dispatch plan, not a live queue. It is unknown if dispatch was not reached. Acceptance does not prove the consumer loaded the data.

`status` reads only this snapshot. It never creates or repairs state, reads configuration, checks output files, contacts 1Password or queries systemd. A missing record gives `never` (no recorded attempt), not proof that no refresh ran. Unknown fields in the report are shown as `unknown` or JSON `null`. With a positive `--max-age`, `stale` compares the age of the last recorded success to that duration, not the age or validity of a secret. Without a threshold or recorded success, staleness is unknown.

A readable report exits 0 even for stale or failed refreshes. Invalid, unsafe or unreadable records exit 1 without printing their contents. Check access and restore a trusted snapshot or move the record aside to begin again.
