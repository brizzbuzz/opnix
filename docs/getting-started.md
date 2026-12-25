# Getting Started with OpNix

OpNix provides secure integration between 1Password and NixOS/nix-darwin/Home Manager for managing secrets during system builds and runtime. This guide will walk you through setting up OpNix on your system.

## Overview

OpNix retrieves secrets from 1Password using service accounts and deploys them securely to your NixOS, macOS (nix-darwin), or Home Manager configurations. It supports:

- **NixOS**: System-wide secret management with systemd integration
- **nix-darwin**: macOS system secret management with launchd integration  
- **Home Manager**: User-specific secret management across platforms

## Prerequisites

1. **1Password account** with a service account
2. **NixOS**, **nix-darwin**, or **Home Manager** setup
3. **Flakes enabled** (recommended but not required)

## Quick Start

### Step 1: Add OpNix to Your Flake

```nix
{
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    opnix.url = "github:brizzbuzz/opnix";
    # ... your other inputs
  };

  outputs = { self, nixpkgs, opnix, ... }: {
    # NixOS configuration
    nixosConfigurations.yourhostname = nixpkgs.lib.nixosSystem {
      modules = [
        opnix.nixosModules.default
        ./configuration.nix
      ];
    };

    # macOS (nix-darwin) configuration
    darwinConfigurations.yourhostname = nix-darwin.lib.darwinSystem {
      modules = [
        opnix.darwinModules.default
        ./configuration.nix
      ];
    };

    # Home Manager configuration
    homeConfigurations.yourusername = home-manager.lib.homeManagerConfiguration {
      modules = [
        opnix.homeManagerModules.default
        ./home.nix
      ];
    };
  };
}
```

### Step 2: Set Up 1Password Service Account

1. **Create a service account** in your 1Password account:
   - Go to Developer Settings in your 1Password account
   - Create a new service account
   - Note the service account token

2. **Grant vault access** to the service account:
   - Give the service account read access to vaults containing your secrets
   - Test access using the 1Password CLI: `op item list --vault YourVault`

### Step 3: Configure Your Secrets

Choose your configuration method based on your setup:

#### Option A: Declarative Configuration (Recommended)

**NixOS/nix-darwin:**
```nix
services.onepassword-secrets = {
  enable = true;
  tokenFile = "/etc/opnix-token";
  
  secrets = {
    databasePassword = {
      reference = "op://Homelab/Database/password";
      owner = "postgres";
      group = "postgres";
      mode = "0600";
    };
    
    sslCertificate = {
      reference = "op://Homelab/SSL/certificate";
      path = "/etc/ssl/certs/app.pem";
      owner = "caddy";
      mode = "0644";
      services = ["caddy"]; # NixOS only; omit on nix-darwin
    };
  };
};
```

**Home Manager:**
```nix
programs.onepassword-secrets = {
  enable = true;
  tokenFile = "/etc/opnix-token";
  
  secrets = {
    sshPrivateKey = {
      reference = "op://Personal/SSH/id_ed25519";
      kind = "file";
      path = ".ssh/id_rsa";
      mode = "0600";
    };
    
    configApiKey = {
      reference = "op://Work/API/key";
      path = ".config/myapp/api-key";
      mode = "0600";
    };
  };
};
```

#### Option B: JSON Configuration Files

Create a secrets configuration file:

```json
{
  "secrets": [
    {
      "path": "databasePassword",
      "reference": "op://Homelab/Database/password"
    },
    {
      "path": "sslCertificate", 
      "reference": "op://Homelab/SSL/certificate"
    }
  ]
}
```

Then reference it in your configuration:

```nix
services.onepassword-secrets = {
  enable = true;
  tokenFile = "/etc/opnix-token";
  configFiles = [ ./secrets.json ];
};
```

### Step 4 (Optional): Inject Secrets into Development Shells

OpNix can hydrate environment variables when you enter a `nix develop` shell. Embed the configuration directly in `flake.nix`—no extra files required:

```nix
let
  opnixEnvConfig = {
    vars = [
      { name = "API_TOKEN"; reference = "op://Homelab/API/token"; }
      { name = "OPTIONAL_SECRET"; reference = "op://Homelab/Legacy/secret"; optional = true; }
    ];
  };
in {
  devShells.default = import ./nix/devshell.nix ({
    inherit pkgs buildOpnix opnixEnvConfig;
  });
}
```

When you run `nix develop`, OpNix will:

- read `OP_SERVICE_ACCOUNT_TOKEN` or `OPNIX_ENV_TOKEN_FILE`
- resolve secrets defined in the embedded configuration
- export them into the shell (`export API_TOKEN='...'`)

> **Tip:** If you rely on a token file, export `OPNIX_ENV_TOKEN_FILE=/path/to/token` before launching the devshell (or place it in your shell profile/`direnv`).
> The devshell defaults this to `$HOME/.config/opnix/token`, so creating that file once keeps things seamless.
> The configuration defined in Nix is passed straight to `opnix env`; no temporary files or manual exports needed.

Set `OPNIX_ENV_DISABLE=1` to skip resolution (useful for offline or CI runs).

### Step 5: Set Up the Service Account Token

**Install OpNix** first (it will be available after rebuilding):

```bash
# Rebuild your system to get the opnix binary
sudo nixos-rebuild switch --flake .
# or for nix-darwin:
darwin-rebuild switch --flake .
# or for Home Manager:
home-manager switch --flake .
```

> **Note:** On NixOS, enabling `services.onepassword-secrets.enable = true` now adds
> `opnix` to `environment.systemPackages` automatically, so the rebuild above is the
> only install step required. If you previously added `opnix` via a manual overlay
> or your own `environment.systemPackages` entry, that entry is now redundant and can
> be removed.

**Set the token** using the OpNix CLI:

```bash
# Set token interactively (recommended)
sudo opnix token set

# For devshells, run as your own user, without sudo
opnix token set --path ~/.config/opnix/token
# Make the devshell discover it automatically
echo 'export OPNIX_ENV_TOKEN_FILE=$HOME/.config/opnix/token' >> ~/.config/opnix/env.sh
echo 'source ~/.config/opnix/env.sh' >> ~/.bash_profile   # adjust for your shell
```

The command reads one line from standard input. To override the destination, pass `--path FILE` once after `set`. Use a regular file, not a symlink. Each replacement belongs to the user running the command and starts with private permissions (`0600`). NixOS and nix-darwin set the system token to `root:onepassword-secrets` and `0640` when their retrieval scripts run.

### Step 6: Deploy Your Configuration

**Rebuild your system:**

```bash
# NixOS
sudo nixos-rebuild switch --flake .

# nix-darwin
darwin-rebuild switch --flake .

# Home Manager
home-manager switch --flake .
```

**Verify secrets are deployed:**

```bash
# Check system secrets (NixOS/nix-darwin)
ls -la /var/lib/opnix/secrets/  # Linux
ls -la /usr/local/var/opnix/secrets/  # macOS

# Check Home Manager secrets
ls -la ~/.ssh/
ls -la ~/.config/myapp/
```

When changing a 1Password reference, keep the old field available until the
new generation has been verified and older generations that use the old field
are no longer expected to be used for rollback. NixOS generations retain the
reference, not the secret value, so an older generation cannot resolve a field
that has already been deleted. See
[Secret Reference Migrations and Rollback Safety](./migration-guide.md#secret-reference-migrations-and-rollback-safety).

## Platform-Specific Notes

### NixOS

- Uses **systemd services** for reliable secret management
- Secrets stored in `/var/lib/opnix/secrets/` by default
- Supports service integration and restart on secret changes
- Missing tokens won't break system boot (graceful degradation)

### macOS (nix-darwin)

- [launchd runs retrieval](configuration-reference.md#nix-darwin-retrieval), not consumer restarts. Configure consumers to reread changed files separately.
- Secrets stored in `/usr/local/var/opnix/secrets/` by default
- Requires explicit group ID configuration (`groupId` option)
- Users must be added to the `onepassword-secrets` group

### Home Manager

- Supports Linux (x86-64 and ARM64) and Apple silicon macOS.
- Relative secret paths resolve under the home directory; absolute paths are also supported
- Runs during Home Manager activation
- Can access system tokens or use separate token files

## Common Patterns

### Web Server SSL Certificates

```nix
services.onepassword-secrets.secrets = {
  sslCert = {
    reference = "op://Homelab/SSL/certificate";
    path = "/etc/ssl/certs/app.pem";
    owner = "caddy";
    group = "caddy";
    mode = "0644";
    services = ["caddy"];
  };
  
  sslKey = {
    reference = "op://Homelab/SSL/private-key";
    path = "/etc/ssl/private/app.key";
    owner = "caddy";
    group = "caddy";
    mode = "0600";
    services = ["caddy"];
  };
};
```

### Consumers That Require Inline Credentials

Nix-generated files such as `services.postgresql.initialScript` are written to
the Nix store. Shell expressions like `$(cat /path/to/secret)` are not expanded
inside those files and must not be used to embed OpNix values during evaluation.

Prefer application options that accept a credential file. If an application
requires an inline value, generate or update its configuration outside the Nix
store during service startup or activation, after OpNix has materialized the
secret. Keep the generated file permissions restrictive and do not log its
contents.

### API Keys for Services

```nix
services.onepassword-secrets.secrets = {
  grafanaSecretKey = {
    reference = "op://Homelab/Grafana/secret-key";
    owner = "grafana";
    group = "grafana";
    services = ["grafana"];
  };
};

services.grafana = {
  enable = true;
  settings.security.secret_key = "$__file{${config.services.onepassword-secrets.secretPaths.grafanaSecretKey}}";
};
```

## Troubleshooting

### Token Issues

**Token file not found:**
```
WARNING: Refresh skipped: token file missing; output availability unknown
INFO: Run 'opnix token set' to configure the token
```

**Solution:** Run `sudo opnix token set` to configure the token.

**Authentication failed:**
```
ERROR: Authentication failed
INFO: Token may be expired or invalid
```

**Solution:** 
1. Verify the token in 1Password
2. Regenerate the service account token if needed
3. Run `sudo opnix token set` with the new token

### Permission Issues

**Cannot write secret file:**
```
ERROR: Cannot write secret file
Secret: sslCert
Target: /etc/ssl/certs/app.pem
Issue: Permission denied
```

**Solution:**
1. Create the target directory: `sudo mkdir -p /etc/ssl/certs`
2. Check parent directory permissions: `ls -la /etc/ssl/`
3. Ensure OpNix service has write access

### Secret Reference Issues

**Secret not found:**
```
ERROR: 1Password reference not found
Secret: apiKey
Reference: op://Vault/Missing-Item/field
Issue: Item 'Missing-Item' not found in vault 'Vault'
```

**Solution:**
1. Verify the secret exists in 1Password
2. Test the reference with 1Password CLI: `op item get "Missing-Item" --vault "Vault"`
3. Check service account vault access permissions

## Next Steps

- Read the [Configuration Reference](./configuration-reference.md) for detailed option documentation
- Check out [Examples](./examples/) for more complex configurations  
- See [Best Practices](./best-practices.md) for security recommendations
- Review [Migration Guide](./migration-guide.md) if upgrading from V0

## Getting Help

- **GitHub Issues**: [Report bugs and request features](https://github.com/brizzbuzz/opnix/issues)
- **Documentation**: Check the full documentation in the `docs/` directory
- **1Password CLI**: Use `op --help` for 1Password CLI documentation
