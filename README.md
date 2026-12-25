# OpNix

Secure 1Password secrets integration for NixOS, nix-darwin, and Home Manager.

This branch includes [unreleased changes](CHANGELOG.md#unreleased) since
[v0.12.0](https://github.com/brizzbuzz/opnix/releases/tag/v0.12.0).
OpNix retrieves fields and binary files and renders templates **at runtime**.
The Nix store holds configuration and references, not the resolved values.

## Quick start

For an existing NixOS flake, add the input and include its module:

```nix
{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  inputs.opnix.url = "github:brizzbuzz/opnix";

  outputs = { nixpkgs, opnix, ... }: {
    nixosConfigurations.example = nixpkgs.lib.nixosSystem {
      system = "x86_64-linux";
      modules = [
        ./configuration.nix
        opnix.nixosModules.default
        {
          services.onepassword-secrets = {
            enable = true;
            secrets.appToken.reference = "op://Example/Service/token";
          };
        }
      ];
    };
  };
}
```

Adapt the host, architecture and reference. Enabling the module installs the
CLI. After rebuilding, set the system token interactively and rerun retrieval:

```sh
sudo opnix token set
sudo systemctl restart opnix-secrets.service
sudo journalctl -u opnix-secrets.service -n 20
sudo test -s /var/lib/opnix/secrets/appToken
```

A missing token can skip retrieval without failing boot. File presence does
not prove freshness, and a successful systemd request does not prove a
consumer loaded the change. See [what happens on failure](docs/configuration-reference.md#what-remains-after-a-failed-refresh).

For nix-darwin, Home Manager and standalone commands use the
[setup guide](docs/getting-started.md). For environment variables see
[development shells](docs/examples/devshell-env.md).

## Documentation

📚 **[Complete Documentation](./docs/README.md)**

- **[Getting Started Guide](./docs/getting-started.md)** - Complete setup walkthrough
- **[Configuration Reference](./docs/configuration-reference.md)** - All configuration options
- **[Examples](./docs/examples/)** - Real-world configuration examples
- **[Best Practices](./docs/best-practices.md)** - Security and operational guidance
- **[Troubleshooting](./docs/troubleshooting.md)** - Common issues and solutions
- **[Migration Guide](./docs/migration-guide.md)** - Upgrade and rollback guidance

## Platform Support

The flake builds for Linux (x86-64 and ARM64) and Apple silicon macOS.
Intel Macs (`x86_64-darwin`) are no longer supported. Intel Mac users can
stay on [v0.12.0](https://github.com/brizzbuzz/opnix/releases/tag/v0.12.0) or maintain a fork.

See the [capability matrix](docs/README.md#capability-matrix) for triggers, file
options and service support. Only NixOS manages consumer units. On macOS
launchd runs retrieval; Home Manager runs during activation.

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
