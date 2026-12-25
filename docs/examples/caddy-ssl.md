# Caddy TLS files on NixOS

This example supplies an existing certificate chain and private key to Caddy.
It does not issue or renew certificates. Use fields containing the complete PEM
data, including line breaks. For a Document or attachment, use `kind = "file"`
and the exact filename in its reference.

## System module

Import `opnix.nixosModules.default` and add:

```nix
{ config, ... }: let
  paths = config.services.onepassword-secrets.secretPaths;
in {
  services.onepassword-secrets = {
    enable = true;
    secrets = {
      siteChain = {
        reference = "op://Example/Site/chain";
        path = "caddy/site.pem";
        owner = "caddy";
        group = "caddy";
        services = ["caddy"];
      };
      siteKey = {
        reference = "op://Example/Site/private-key";
        path = "caddy/site.key";
        owner = "caddy";
        group = "caddy";
        services = ["caddy"];
      };
    };
  };

  services.caddy = {
    enable = true;
    virtualHosts."example.com".extraConfig = ''
      tls ${paths.siteChain} ${paths.siteKey}
      respond "ok"
    '';
  };
}
```

The generated Caddy configuration contains only paths. Both files default to
`0600`. The Caddy account must be able to traverse the parent directories.
Do not put its key beneath a root-only directory, relax permissions on a
shared system directory, or give Caddy access to the 1Password token.

For multiple sites, use unique camelCase keys. You can set
`pathTemplate = "caddy/{site}/{name}";` on the OpNix module and opt in **per
secret**, for example `path = ""; variables = { site = "example.com"; name = "site.key"; };`.
Omitting the path uses the secret key instead. See [migration notes](../migration-guide.md).

## Verify retrieval and rotation

After a refresh, check access, expiry and the service result without printing
the key. Adjust the paths for a custom output directory.

```sh
sudo -u caddy test -r /var/lib/opnix/secrets/caddy/site.key
sudo -u caddy openssl x509 -in /var/lib/opnix/secrets/caddy/site.pem -noout -enddate
systemctl show caddy.service -p After -p Wants -p ActiveState -p Result
```

The default NixOS integration requests one nonblocking `try-restart` for the
shared unit when either file changes. It does not start a normally stopped unit.
Ordering does not ensure a successful first retrieval. Confirm the certificate
served by the running site, not just the one on disk.

The local watcher does not detect rotations in 1Password. Refresh manually or
[enable polling](README.md#poll-for-remote-changes-on-nixos). Publish matching
pairs in the provider. A late filesystem failure can leave different versions
on disk. Fix the cause, retry the entire configuration and verify the pair
before restarting a consumer. Check the [recovery guide](../troubleshooting.md).

On nix-darwin, adapt the file declarations to the actual account and paths.
Omit the NixOS Caddy configuration and service lists. The launchd retrieval
job does not notify Caddy.
