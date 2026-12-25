# Getting started

Choose the [platform integration](README.md#capability-matrix) that owns the
files. The examples use synthetic references. Replace them with references
accessible to a least-privilege 1Password service account. Never commit the
token or put it in Nix. Rotate test credentials after testing.

## 1. Import one module

Add `inputs.opnix.url = "github:brizzbuzz/opnix";` to your flake and include
`opnix` in the arguments to `outputs`. In the existing host or home
configuration, append **one** of these values to `modules`:

- NixOS: `opnix.nixosModules.default`
- nix-darwin: `opnix.darwinModules.default`
- Home Manager: `opnix.homeManagerModules.default`

Commit the reviewed lock file. An untagged input follows the development branch
when updated. Check [migration notes](migration-guide.md) before updating.

## 2. Declare a file

For NixOS or nix-darwin, put this in a module included by the system:

```nix
{
  services.onepassword-secrets = {
    enable = true;
    secrets.appToken = {
      reference = "op://Example/Service/token";
      path = "app/token";
      mode = "0600";
    };
  };
}
```

This creates a root-only file under the system output directory. For an
unprivileged consumer, configure the file's owner and group or use a credential
facility such as [systemd LoadCredential](examples/README.md#start-a-reconciliation-oneshot-on-change).
Do not grant access to the provider token merely to read one output.
On macOS, check that the default group ID 600 is unused or set `groupId`.

For Home Manager, use a private user token instead:

```nix
{ config, ... }: {
  programs.onepassword-secrets = {
    enable = true;
    tokenFile = "${config.home.homeDirectory}/.config/opnix/token";
    secrets.appToken = {
      reference = "op://Example/Service/token";
      path = ".config/example/token";
    };
  };
}
```

For external JSON, use `configFiles = [ ./secrets.json ];` inside the chosen
module instead of `secrets`. The same JSON works with the [standalone CLI](#standalone-cli).

## 3. Install and configure the token

Review and apply your normal generation. A first run without a token can skip
retrieval; consumers may not be ready. If that is unsafe, provision the token
first using the matching CLI. NixOS and Home Manager install it when enabled.
On nix-darwin the module installs it for the listed `users`, who also gain token
access. To avoid granting that access, use the package from the pinned checkout:
`nix build .#default`, then use `./result/bin/opnix`.

Choose the command matching your configuration:

```sh
# System token (NixOS or nix-darwin)
sudo opnix token set

# Private user token (Home Manager example or development shell; no sudo)
opnix token set --path "$HOME/.config/opnix/token"
```

Use a private terminal: the command reads one line and does not mask terminal
input. It replaces a regular file with mode `0600`. System wrappers set
`root:onepassword-secrets` and `0640` when using that file. A nonempty
`OP_SERVICE_ACCOUNT_TOKEN` in the **retrieval process** takes precedence.
Your interactive shell's environment need not reach a system service.

## 4. Refresh and verify

After restoring a token, explicitly run the appropriate retrieval step. A
rebuild alone may not rerun an unchanged service.

- **NixOS:** `sudo systemctl restart opnix-secrets.service`. Check the latest
  journal entries and `sudo test -s /var/lib/opnix/secrets/app/token`.
- **nix-darwin:** for an already loaded job, use
  `sudo launchctl kickstart system/org.nixos.opnix-secrets`. Check
  `/var/log/opnix-secrets.log` and `sudo test -s /usr/local/var/opnix/secrets/app/token`.
- **Home Manager:** rerun your normal activation, for example
  `home-manager switch --flake .`. Check `test -s "$HOME/.config/example/token"`.

These checks assume a nonempty token. They establish presence, not freshness.
Check for [complete, partial, failed or skipped retrieval](troubleshooting.md)
and verify the application independently. Do not print file contents.

## Standalone CLI

Save this as `secrets.json` in a trusted directory:

```json
{
  "secrets": [
    {"name": "appToken", "path": "app/token", "reference": "op://Example/Service/token", "mode": "0600"}
  ]
}
```

With a user token, run the following outside the source tree. Keep outputs and
status private and separate. Only the first command contacts the provider.

```sh
opnix secret --config secrets.json --token-file "$HOME/.config/opnix/token" \
  --output "$HOME/.local/share/example" --status-dir "$HOME/.local/state/opnix/example"
opnix status --status-dir "$HOME/.local/state/opnix/example" --format json --max-age 24h
```

For environment variables instead of files, see the [devshell example](examples/devshell-env.md).
For database passwords, use a [runtime file consumer](examples/postgresql.md);
Nix evaluation cannot read the deployed value.
