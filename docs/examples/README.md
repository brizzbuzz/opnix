# OpNix Examples

This directory contains real-world configuration examples for common OpNix use cases across different platforms and scenarios.

## Table of Contents

### Basic Examples
### Available Examples
- [Basic Home Manager Setup](./basic-home-manager.md) - User-level secret management
- [Caddy Web Server](./caddy-ssl.md) - SSL certificates and reverse proxy configuration  
- [PostgreSQL](./postgresql.md) - Database credentials and SSL certificates
- [Development Shell Environment Variables](./devshell-env.md) - Export 1Password secrets into devshells

### More Examples Coming Soon
We're working on expanding our example collection. Check back for more examples covering:
- Basic NixOS and nix-darwin setups
- Additional web services (Nginx, Traefik)
- Database configurations (MySQL, Redis)
- Application services (Grafana, Nextcloud)
- Advanced patterns and multi-environment setups

## Quick Reference

### Start a reconciliation oneshot on change

This NixOS example assumes a local helper that reads a credential file and sets the application's desired state only if it differs. Replace the helper path with your own executable. Repeated requests must be safe, and the helper must not log credentials.

```nix
{ config, ... }: {
  services.onepassword-secrets = {
    enable = true;
    systemdIntegration = {
      enable = true;
      changeDetection.enable = true;
    };
    secrets.appToken = {
      reference = "op://Example/Service/token";
      services.reconcile.startOnChange = true;
    };
  };

  systemd.services.reconcile.serviceConfig = {
    Type = "oneshot";
    RemainAfterExit = false;
    LoadCredential = "token:${config.services.onepassword-secrets.secretPaths.appToken}";
    ExecStart = "/usr/local/bin/reconcile-app --token-file %d/token";
  };
}
```

After a successful run the unit becomes inactive. A later token change starts it again, even if an operator stopped it. To react to rendered content instead, set `templates.<name>.services.reconcile.startOnChange = true` and point `LoadCredential` at the template path. A successful dispatch means systemd accepted the request; check the unit result separately.

### Allow more time for a large refresh

```nix
# Applies to each boot, polling and watcher retrieval.
services.onepassword-secrets.timeout = "10m";
```

For an equivalent manual run, use `opnix secret --config secrets.json --timeout 10m` under the same account. The [lock wait](../configuration-reference.md#concurrent-refreshes-and-timeouts) is separate from the retrieval deadline.

### Poll for remote changes on NixOS

Polling is off by default. To enable it for an existing configuration:

```nix
services.onepassword-secrets.systemdIntegration.polling = {
  enable = true;
  interval = "45min";
};
```

If a poll reports a watcher restoration failure, check both units without starting another refresh:

```sh
systemctl status opnix-secrets-poll.service opnix-secrets-watcher.path
```

### Check a skipped refresh

If the service reports `Refresh skipped: token file missing; output availability unknown`, check a required path without printing its contents:

```bash
sudo test -f /var/lib/opnix/secrets/appToken
```

Exit 0 from this check means a regular file exists, not that its value is current. Restore token access, rerun the refresh and confirm it completed.

### Common Patterns

#### Basic Secret Declaration
```nix
services.onepassword-secrets.secrets = {
  serviceCredential = {
    reference = "op://Vault/Item/field";
    owner = "service-user";
    group = "service-group";
    mode = "0600";
    services = ["service-name"];
  };
  
  sslCertificate = {
    reference = "op://Homelab/SSL Certificates/example.com/cert";
    owner = "caddy";
    group = "caddy";
    mode = "0644";
  };
};
```

#### Sharing a Secret Across Paths

Use a single regular file and a symbolic link for each additional name. If migrating from hard links, first identify every name for the file and migrate the aliases. The primary file must have only one hard link before OpNix runs.

```nix
services.onepassword-secrets.secrets.serviceCredential = {
  reference = "op://Example/Service/password";
  path = "/run/secrets/service/password";
  symlinks = ["/run/secrets/legacy/password"];
};
```

#### Private Change State

Use a dedicated, persistent directory for the NixOS service's change history. Keep it separate from published secrets. OpNix creates missing state directories but does not adjust existing parent permissions.

```nix
services.onepassword-secrets.systemdIntegration.changeDetection = {
  enable = true;
  hashFile = "/var/lib/opnix/state/changes.json";
};
```

If moving an existing installation, migrate its valid state file with mode `0600` to avoid treating all outputs as changed.

#### Custom Path with Service Integration
```nix
services.onepassword-secrets.secrets = {
  sslCertificate = {
    reference = "op://Homelab/SSL/certificate";
    path = "/etc/ssl/certs/app.pem";
    owner = "caddy";
    group = "caddy";
    mode = "0644";
    services = {
      caddy = {
        restart = true;
        after = ["opnix-secrets.service"];
      };
    };
  };
};
```

To attempt each systemd action once without retrying it, set:

```nix
services.onepassword-secrets.systemdIntegration.errorHandling.maxRetries = 0;
```

#### Home Manager User Secrets
```nix
programs.onepassword-secrets.secrets = {
  sshPrivateKey = {
    reference = "op://Personal/SSH/private-key";
    path = ".ssh/id_rsa";
    mode = "0600";
  };
};
```

### Configuration File Examples

#### Simple JSON Configuration
```json
{
  "secrets": [
    {
      "path": "databasePassword",
      "reference": "op://Homelab/Database/password"
    }
  ]
}
```

#### Multi-Service JSON Configuration
```json
{
  "secrets": [
    {
      "path": "caddy/ssl-cert",
      "reference": "op://Homelab/SSL/certificate",
      "owner": "caddy",
      "group": "caddy",
      "mode": "0644"
    },
    {
      "path": "postgres/password",
      "reference": "op://Homelab/Database/password",
      "owner": "postgres",
      "group": "postgres",
      "mode": "0600"
    }
  ]
}
```

## Getting Started

1. **Choose an example** that matches your use case
2. **Review the prerequisites** for each example
3. **Adapt the configuration** to your specific environment
4. **Test in a development environment** first
5. **Apply to production** after validation

## Contributing Examples

If you have a working OpNix configuration that others might find useful:

1. **Create a new markdown file** following the naming convention
2. **Include complete configuration** with explanations
3. **Add prerequisites and setup steps**
4. **Include troubleshooting tips** specific to your use case
5. **Submit a pull request** with your example

### Example Template

```markdown
# Service Name Configuration

Brief description of what this example demonstrates.

## Prerequisites

- List of requirements
- Specific versions if needed
- External dependencies

## Configuration

### 1Password Setup
Instructions for setting up items in 1Password.

### NixOS Configuration
Complete Nix configuration with explanations.

### Validation
Steps to verify the configuration works.

## Troubleshooting

Common issues and solutions specific to this example.

## Related Examples

Links to related configurations.
```

## Best Practices Demonstrated

Each example demonstrates one or more best practices:

- **Security**: Proper permissions and ownership
- **Reliability**: Service dependencies and error handling
- **Maintainability**: Clear configuration structure
- **Performance**: Efficient secret management
- **Monitoring**: Health checks and logging

## Platform Support Matrix

| Example | NixOS | nix-darwin | Home Manager |
|---------|-------|------------|--------------|
| Basic Setup | ✅ | ✅ | ✅ |
| Web Services | ✅ | ⚠️ | ❌ |
| Databases | ✅ | ⚠️ | ❌ |
| Development | ✅ | ✅ | ✅ |
| Multi-User | ✅ | ✅ | ✅ |

Legend:
- ✅ Supported and documented
- ❌ Not applicable for this platform
- ⚠️ Partial support or platform-specific limitations

On nix-darwin, use the file paths in consumer configuration but omit `services = ["caddy"];` and similar lists. [launchd runs OpNix](../configuration-reference.md#nix-darwin-retrieval) to write files. Configure Caddy or PostgreSQL reloads separately.

## Need Help?

- **Check the [Troubleshooting Guide](../troubleshooting.md)** for common issues
- **Review [Best Practices](../best-practices.md)** for security recommendations
- **Read the [Configuration Reference](../configuration-reference.md)** for detailed options
- **Open an issue** on GitHub if you can't find what you need

Remember to never commit actual secrets or tokens to version control when adapting these examples!
