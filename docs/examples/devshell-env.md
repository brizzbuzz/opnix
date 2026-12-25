# Development shell environment variables

The development shell is optional. Use a private user token, not a token
embedded in a flake or committed environment file. For the bundled hook the
default token path is `$HOME/.config/opnix/token`. The standalone CLI defaults
to `/etc/opnix-token` unless you specify `--token-file`.

## Flake example

Choose a [supported system](../README.md#capability-matrix) and replace the
example references. Import the helper from the pinned input, not a nonexistent
`./nix/devshell.nix` in your project.

```nix
{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  inputs.opnix.url = "github:brizzbuzz/opnix";

  outputs = { nixpkgs, opnix, ... }: let
    system = "x86_64-linux";
    pkgs = import nixpkgs { inherit system; };
  in {
    devShells.${system}.default = import (opnix + "/nix/devshell.nix") {
      inherit pkgs;
      buildOpnix = opnix.packages.${system}.default;
      opnixEnvConfig.vars = [
        { name = "API_TOKEN"; reference = "op://Example/Service/token"; }
        { name = "LOCAL_DB_PASSWORD"; reference = "op://Example/Database/password"; optional = true; }
        { name = "STATIC_ENV"; value = "dev"; }
      ];
    };
  };
}
```

Only put **nonsecret** literals in `value`. Devshell configuration is visible
in the Nix store. Enter once with retrieval disabled to set the token if the
CLI is not already installed:

```sh
OPNIX_ENV_DISABLE=1 nix develop
opnix token set --path "$HOME/.config/opnix/token"
exit
nix develop
test -n "${API_TOKEN:-}"
```

Run these in a private terminal without shell tracing. The hook evaluates
shell-formatted exports on success. A required lookup failure prints a warning
and leaves the shell open. An optional failure omits that export. Neither
clears variables inherited from an earlier shell. Start clean; presence alone
does not verify freshness. Child processes can inherit exported credentials.

- Nonempty `OPNIX_ENV_DISABLE` skips hook resolution.
- `OPNIX_ENV_TOKEN_FILE` overrides the hook's file path at runtime.
- A nonempty `OP_SERVICE_ACCOUNT_TOKEN` takes precedence over the file.

## Standalone output formats

This static example needs no token. Replace `json` with `shell` or `dotenv`
to compare formats. For a JSON file, use `opnix env --config env.json --format json`.

```sh
opnix env --config-json '{"vars":[{"name":"STATIC_ENV","value":"dev"}]}' --format json
```

For real references, stdout contains plaintext. Pipe it only to a trusted
consumer, never logs or a shared terminal. Check the exit code before using
the output. Use the CLI directly where a failed lookup must stop a CI job.
