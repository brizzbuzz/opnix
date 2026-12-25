# Home Manager: SSH key and API token

Import `opnix.homeManagerModules.default` as described in [Getting started](../getting-started.md).
Use a private service account limited to the necessary vaults. This example
assumes the key is a Document named `id_ed25519` and the API token is a field.

## Home module

```nix
{ config, lib, pkgs, ... }: let
  paths = config.programs.onepassword-secrets.secretPaths;
in {
  programs.onepassword-secrets = {
    enable = true;
    tokenFile = "${config.home.homeDirectory}/.config/opnix/token";
    secrets = {
      sshPrivateKey = {
        reference = "op://Example/SSH/id_ed25519";
        kind = "file";
        path = ".ssh/example_key";
        mode = "0600";
      };
      githubToken = {
        reference = "op://Example/Development/token";
        path = ".config/example/gh-token";
        mode = "0600";
      };
    };
  };

  home.packages = [
    (pkgs.writeShellScriptBin "gh-with-opnix" ''
      set -eu
      GH_TOKEN="$(${pkgs.coreutils}/bin/cat -- ${lib.escapeShellArg paths.githubToken})"
      test -n "$GH_TOKEN"
      export GH_TOKEN
      exec ${pkgs.gh}/bin/gh "$@"
    '')
  ];
}
```

The wrapper reads the file when invoked and passes the token to that process
and its children. Avoid shell tracing. A file in an arbitrary directory does
not automatically configure an application. For SSH, point the intended host's
`IdentityFile` at `~/.ssh/example_key`. If the key is a field instead, omit
`kind = "file"` and use its field reference. For a complete application config,
see [runtime templates](../runtime-templates.md).

Do not declare these destinations in `home.file` too. Keep `~/.ssh` private.
Home Manager defaults to the home user and group `users` on Linux or `staff`
on macOS. Adjust the group to one you belong to if necessary.

## Set up and verify

After the CLI is installed, run as the home user, not root:

```sh
opnix token set --path "$HOME/.config/opnix/token"
home-manager switch --flake .
test -s "$HOME/.ssh/example_key"
test -s "$HOME/.config/example/gh-token"
ls -l "$HOME/.ssh/example_key" "$HOME/.config/example/gh-token"
```

The default module token path is `/etc/opnix-token`; the declaration above
overrides it. Membership in the system token group grants the account's vault
access, not just access to these files. Prefer a dedicated token.

A missing token without an environment override skips retrieval but not later
activation steps. Empty or unreadable files still fail. After a skip or failure
the files can be absent or stale. Restore access, reactivate and confirm
`refresh=complete`. Home Manager has no consumer dispatcher or polling timer.
Check the application separately, without printing credentials or their prefixes.
