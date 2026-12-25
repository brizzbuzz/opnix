# OpNix

Secure 1Password secrets integration for NixOS, nix-darwin, and Home Manager.

## Features

- **Declarative Secrets**: Define secrets directly in Nix configuration
- **Service Integration**: NixOS can restart systemd consumers on changes. [nix-darwin](docs/configuration-reference.md#nix-darwin-retrieval) uses launchd for retrieval only.
- **Multi-Platform**: Full support for NixOS, nix-darwin, and Home Manager
- **Secure**: Uses 1Password service accounts with proper file permissions
- **Reliable**: systemd services ensure secrets are available without breaking system boot
- **Developer Shells**: Export 1Password secrets as environment variables inside flake devshells

## Quick Start

Add OpNix to your flake:

```nix
{
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    opnix.url = "github:brizzbuzz/opnix";
  };

  outputs = { nixpkgs, opnix, ... }: {
    # NixOS
    nixosConfigurations.yourhostname = nixpkgs.lib.nixosSystem {
      modules = [
        opnix.nixosModules.default
        ./configuration.nix
      ];
    };

    # nix-darwin
    darwinConfigurations.yourhostname = nix-darwin.lib.darwinSystem {
      modules = [
        opnix.darwinModules.default
        ./configuration.nix
      ];
    };

    # Home Manager
    homeConfigurations.yourusername = home-manager.lib.homeManagerConfiguration {
      modules = [
        opnix.homeManagerModules.default
        ./home.nix
      ];
    };
  };
}
```

Configure secrets:

```nix
# NixOS/nix-darwin
services.onepassword-secrets = {
  enable = true;
  tokenFile = "/etc/opnix-token";
  secrets = {
    databasePassword = {
      reference = "op://Homelab/Database/password";
      owner = "postgres";
      services = ["postgresql"]; # NixOS only; omit on nix-darwin
    };
  };
};

# Home Manager
programs.onepassword-secrets = {
  enable = true;
  secrets = {
    sshPrivateKey = {
      reference = "op://Personal/SSH/private-key";
      path = ".ssh/id_rsa";
      mode = "0600";
    };
  };
};
```

Set up your token:

```bash
sudo nixos-rebuild switch --flake .
sudo opnix token set
sudo systemctl restart opnix-secrets.service
```

> **Note:** On NixOS, `opnix` is automatically added to `environment.systemPackages` once
> `services.onepassword-secrets.enable = true` and you rebuild — no separate CLI install or
> overlay needed. If you previously added `opnix` manually on NixOS, that entry is now
> redundant and can be removed. (On nix-darwin and Home Manager, CLI installation is
> unchanged.)

## Documentation

📚 **[Complete Documentation](./docs/README.md)**

- **[Getting Started Guide](./docs/getting-started.md)** - Complete setup walkthrough
- **[Configuration Reference](./docs/configuration-reference.md)** - All configuration options
- **[Examples](./docs/examples/)** - Real-world configuration examples
- **[Best Practices](./docs/best-practices.md)** - Security and operational guidance
- **[Troubleshooting](./docs/troubleshooting.md)** - Common issues and solutions
- **[Migration Guide](./docs/migration-guide.md)** - Upgrading from V0 to V1

## Platform Support

The flake builds for Linux (x86-64 and ARM64) and Apple silicon macOS.
Intel Macs (`x86_64-darwin`) are no longer supported. Intel Mac users can
stay on [v0.12.0](https://github.com/brizzbuzz/opnix/releases/tag/v0.12.0) or maintain a fork.

| Platform | Module | Use Case |
|----------|--------|----------|
| **NixOS** | `nixosModules.default` | System-wide secret management |
| **nix-darwin** | `darwinModules.default` | macOS system secrets |
| **Home Manager** | `homeManagerModules.default` | User-specific secrets |

## Getting Help

- **📖 Documentation**: Start with the [Getting Started Guide](./docs/getting-started.md)
- **🐛 Issues**: [Report bugs and request features](https://github.com/brizzbuzz/opnix/issues)
- **💬 Discussions**: [Ask questions and share configurations](https://github.com/brizzbuzz/opnix/discussions)

## License

[MIT License](LICENSE)
