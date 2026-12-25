# PostgreSQL credentials for a NixOS client

OpNix can supply a PostgreSQL **client** with a password file. It does not create
database roles, change passwords in PostgreSQL, or make the server accept a
rotated credential. Restarting PostgreSQL alone cannot do that either.

## Supply a libpq password file

Store a complete, correctly escaped [libpq password file](https://www.postgresql.org/docs/current/libpq-pgpass.html)
as a 1Password Document. It must match the host, port, database and user the
client uses. This example assumes an existing `reporter.service` running as
`reporter`, with a matching group and a libpq client that reads `PGPASSFILE`.
Use the [NixOS module](../getting-started.md) and add:

```nix
{ config, ... }: {
  services.onepassword-secrets = {
    enable = true;
    secrets.reporterPassfile = {
      reference = "op://Example/Reporter/pgpass";
      kind = "file";
      path = "reporter.pgpass";
      owner = "reporter";
      group = "reporter";
      mode = "0600";
      services = ["reporter"];
    };
  };

  systemd.services.reporter.environment.PGPASSFILE =
    config.services.onepassword-secrets.secretPaths.reporterPassfile;
}
```

The service environment contains the **path**, not the password. Ensure the
service can traverse the parent directories. libpq ignores password files with
group or world access on Unix. Do not also set `PGPASSWORD`.

## Rotate and verify

1. Coordinate the database-side change with the application owner. Where
   possible, keep the old login usable until the new login is verified.
2. Update the Document, then refresh OpNix. Changing an item in 1Password
   does not itself trigger the local watcher. Use a manual refresh or opt into
   [polling](README.md#poll-for-remote-changes-on-nixos).
3. Check the refresh summary, file access and application health. Test a **new**
   connection, not just an existing pool. A restart request is not proof of
   authentication. Resolve any pending actions before revoking old access.

```sh
sudo -u reporter test -r /var/lib/opnix/secrets/reporter.pgpass
systemctl show reporter.service -p ActiveState -p Result
```

For an inactive reconciliation job, see the [oneshot example](README.md#start-a-reconciliation-oneshot-on-change).
Make the job safe to repeat. Database changes require your own application logic.

## Avoid embedding passwords in SQL

A Nix-generated `services.postgresql.initialScript` goes into the Nix store.
SQL does not evaluate shell substitutions such as `$(cat ...)`. An initialization
script is not a rotation hook. Never read a password into Nix or splice it into
SQL, command arguments or logs. Runtime templates do not perform SQL or
password-file escaping. Prefer a file already encoded for its consumer.
