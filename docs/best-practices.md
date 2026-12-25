# Best Practices Guide

This guide covers security, performance, and operational best practices for using OpNix in production environments.

## Security Best Practices

### 1Password Service Account Security

#### Use Dedicated Service Accounts
- **Create separate service accounts** for different environments (dev, staging, prod)
- **Use descriptive names** like `opnix-prod-web-servers` or `opnix-staging-database`
- **Document service account purpose** and scope in your infrastructure documentation

#### Minimal Vault Access
```nix
# Good: Separate vaults for different purposes
secrets = {
  databasePassword = {
    reference = "op://Database-Prod/PostgreSQL/password";
  };
  sslCert = {
    reference = "op://SSL-Certificates/Web-Server/certificate";
  };
};

# Avoid: Using a single vault for everything
# This requires broader service account permissions
```

#### Token Rotation Strategy
- **Rotate tokens quarterly** or after security incidents
- **Use automation** to update tokens across infrastructure
- **Monitor token usage** in 1Password activity logs
- **Have emergency procedures** for token compromise

### Token Management

#### Secure Token Storage
```nix
# Good: Restricted permissions
services.onepassword-secrets = {
  tokenFile = "/etc/opnix-token";  # 640 permissions, root:onepassword-secrets
};

# Avoid: World-readable tokens
# Don't store tokens in /tmp or with 644 permissions
```

#### Token File Best Practices

On NixOS use `sudo opnix token set`, then `sudo systemctl restart opnix-secrets.service`.
The CLI writes a private 0600 file. When the system wrapper uses the file, it
sets 0640 and root:onepassword-secrets. Group membership grants provider
access, not just access to outputs. Keep private user tokens at 0600.

#### Environment-Specific Tokens
```nix
# Use different token files for different environments
services.onepassword-secrets = {
  tokenFile = 
    if config.networking.hostName == "prod-server" 
    then "/etc/opnix-prod-token"
    else "/etc/opnix-dev-token";
};
```

### Secret File Security

#### Restrictive Permissions
```nix
# Default to most restrictive permissions
secrets = {
  databasePassword = {
    reference = "op://Vault/DB/password";
    mode = "0600";  # Owner read/write only
    owner = "postgres";
    group = "postgres";
  };
  
  # Only use broader permissions when necessary
  sslCertificate = {
    reference = "op://Vault/SSL/cert";
    mode = "0640";  # Readable by service group
    owner = "caddy";
    group = "caddy";
  };
};
```

#### Dedicated Users and Groups
```nix
# Create dedicated users for services
users.users.app-service = {
  isSystemUser = true;
  group = "app-service";
  home = "/var/lib/app-service";
};

users.groups.app-service = {};

# Use dedicated user for secrets
services.onepassword-secrets.secrets.appConfig = {
  reference = "op://Vault/App/config";
  owner = "app-service";
  group = "app-service";
  mode = "0600";
};
```

#### Secure Secret Paths
```nix
# Good: Use system directories with proper permissions
secrets = {
  sslCert = {
    reference = "op://Vault/SSL/cert";
    path = "/etc/ssl/certs/app.pem";  # Standard system location
  };
};

# Avoid: User-writable or predictable locations
# Don't use /tmp, /var/tmp, or world-writable directories
```

### Network Security

#### Firewall Considerations
- **Ensure outbound HTTPS** (443) is allowed for 1Password API access
- **Monitor network traffic** to 1Password servers
- **Use network policies** to restrict which services can access secrets

#### DNS Security
- **Use secure DNS** resolvers to prevent DNS hijacking
- **Consider DNS over HTTPS** in high-security environments
- **Monitor DNS queries** to 1Password domains

## Performance Best Practices

### Efficient Secret Management

#### Batch Secret Retrieval
```nix
# Good: Group related secrets together
configFiles = [
  ./secrets/database.json     # All database secrets
  ./secrets/web-server.json   # All web server secrets
  ./secrets/monitoring.json   # All monitoring secrets
];

# Avoid: Many small config files
# This creates unnecessary 1Password API calls
```

#### Minimize API Calls

Keep related outputs in one declaration set or one JSON file. Each configuration
runs separately. Within a refresh, OpNix batches distinct field references and
shares file lookups. Change detection does not skip provider retrieval.
See [local measurements](benchmarks.md) for the scope of these optimizations.

#### Change Detection Optimization
```nix
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  changeDetection = {
    enable = true;  # Track content for consumer notifications
    hashFile = "/var/lib/opnix/secret-hashes.json";
  };
};
```

#### Automatic Secret Polling

The path watcher only observes local file changes. Enable polling when OpNix
must discover values changed remotely in 1Password:

```nix
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  polling = {
    enable = true;
    interval = "6h";
  };
};
```

Boot-time retrieval remains immediate. The first timer poll runs after the
configured interval, then repeats at that cadence. Each poll uses the normal
content-based change detection. Pending actions and recovery starts can still
be retried even when files are unchanged.

Use a longer interval to reduce provider traffic. A failed poll is visible in
`opnix-secrets-poll.service` logs and waits for the next timer activation; exit
status `75` still indicates 1Password rate limiting. To trigger one poll after
the rate limit clears:

```bash
sudo systemctl start opnix-secrets-poll.service
sudo journalctl -u opnix-secrets-poll.service --since "10 minutes ago"
```

### System Resource Management

#### Memory Usage
- **Monitor memory usage** during secret retrieval
- **Use swap if necessary** for systems with limited RAM
- **Consider batch sizes** for large numbers of secrets

#### Disk Space
```nix
# Monitor disk usage in secret directories
services.onepassword-secrets = {
  outputDir = "/var/lib/opnix/secrets";  # Ensure adequate space
};

# Consider log rotation for OpNix logs
services.logrotate.settings.opnix = {
  files = [ "/var/log/opnix*.log" ];
  frequency = "daily";
  rotate = 7;
  compress = true;
};
```

#### Service Startup Optimization
```nix
# Optimize service dependencies
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  services = ["caddy" "postgresql"];  # Only essential services
  restartOnChange = true;
};

# Avoid circular dependencies
# Don't make opnix-secrets depend on services that need secrets
```

## Operational Best Practices

### Configuration Management

#### Version Control
```nix
# Good: Store configuration in version control
services.onepassword-secrets = {
  configFiles = [ ./secrets/config.json ];  # Tracked in git
  secrets = {
    # Declarative configuration tracked in git
  };
};

# Include in your flake.nix inputs
inputs.opnix.url = "github:brizzbuzz/opnix";  # Review and commit flake.lock
```

#### Configuration Organization
```
secrets/
├── database.json       # Database credentials
├── ssl-certs.json      # SSL certificates
├── api-keys.json       # API keys and tokens
├── monitoring.json     # Monitoring credentials
└── backups.json        # Backup service credentials
```

#### Documentation
```nix
# Document your secrets configuration
services.onepassword-secrets.secrets = {
  databasePassword = {
    reference = "op://Homelab/PostgreSQL-Main/password";
    # Used by: postgresql.service, backup-service
    # Rotation: Monthly via automation
    # Emergency contact: ops-team@company.com
  };
};
```

### Monitoring and Alerting

#### Health Checks

Check the latest attempt, required paths as the consumer user, and live application
health independently. A successful oneshot, a readable file or a new mtime is not
proof of freshness. Monitor [summary counters](configuration-reference.md#reading-refresh-summaries)
and skips. For standalone invocations, consider [local status](status.md).
The systemd exporter alone cannot establish provider access or successful rotation.

#### Log Monitoring
```bash
# Monitor OpNix logs for issues
journalctl -u opnix-secrets.service -f

# Set up log alerts for common issues
# - Authentication failures
# - Network connectivity issues
# - Secret retrieval failures
# - Permission denied errors
```

### Disaster Recovery

#### Backup Strategies
```nix
# Backup strategy for OpNix configuration
services.onepassword-secrets = {
  # Primary configuration
  configFiles = [ ./secrets/prod.json ];
  
  # Emergency fallback configuration
  # configFiles = [ ./secrets/emergency.json ];
};

# Document emergency procedures:
# 1. How to access emergency credentials
# 2. How to switch to backup 1Password account
# 3. How to restore from configuration backups
```

#### Emergency Access
```bash
# Emergency access procedures
# 1. Access to emergency 1Password account
# 2. Local admin access to servers
# 3. Network access during outages
# 4. Contact information for team members

# Emergency token setup
sudo opnix token set --path /etc/opnix-emergency-token
```

#### Recovery Testing
```bash
# Regularly test disaster recovery procedures
# 1. Test with expired tokens
# 2. Test with network outages
# 3. Test with 1Password service outages
# 4. Test configuration rollbacks
```

### Development and Testing

Use separate development accounts and synthetic fixtures. Never expose a
production service account to a pull request or an untrusted development shell.

#### Testing Strategy
```bash
# Test configuration changes
nix build .#nixosConfigurations.hostname.config.system.build.toplevel
# Review changes before applying

# Test in staging environment first
nixos-rebuild test --flake .#staging-server

# Validate secrets after deployment
sudo systemctl status opnix-secrets.service
sudo journalctl -u opnix-secrets.service
```

For the project's fixtures and supported build targets, see the
[release checklist](release-checklist.md). Never use real credentials in CI.

## Troubleshooting Best Practices

### Debugging Tools

#### Log Analysis
```bash
# Structured log analysis
journalctl -u opnix-secrets.service --output=json | jq '.MESSAGE'

# Filter for specific issues
journalctl -u opnix-secrets.service | grep -E "(ERROR|WARN)"

# Monitor real-time logs
journalctl -u opnix-secrets.service -f --output=cat
```

#### Configuration Validation

Build the intended generation without activation. Do not dump provider item
JSON or evaluated secret configuration into CI logs.

#### System State Inspection
```bash
# Check secret file permissions
find /var/lib/opnix/secrets -type f -exec ls -la {} \;

# Verify service dependencies
systemctl list-dependencies opnix-secrets.service

# Check group membership
groups $(whoami)
getent group onepassword-secrets
```

### Common Issues and Solutions

#### Permission Problems

Check traversal and read access as the consumer. Never use recursive chmod or
chown to repair a secret tree: doing so can expose private files and remove
directory search permissions. Correct the per-file declaration and refresh.
See [troubleshooting](troubleshooting.md) for token, provider and network issues.

#### Service Integration Issues
```bash
# Check service dependencies
systemctl show opnix-secrets.service -p After
systemctl show caddy.service -p After

# Verify service restart behavior
systemctl restart opnix-secrets.service
systemctl status caddy.service
```

## Migration Best Practices

### Upgrading OpNix Versions

#### Pre-upgrade Checklist
- [ ] **Review the configuration backup** and protect any sensitive state
- [ ] **Review changelog** for breaking changes
- [ ] **Test in staging environment** first
- [ ] **Verify 1Password service account** permissions
- [ ] **Check system compatibility** (NixOS version, etc.)

#### Upgrade Process
```bash
# 1. Update flake input
nix flake update opnix

# 2. Test configuration
nix build .#nixosConfigurations.hostname.config.system.build.toplevel

# 3. Apply in test mode first
sudo nixos-rebuild test --flake .

# 4. Verify services are working
sudo systemctl status opnix-secrets.service

# 5. Apply permanently
sudo nixos-rebuild switch --flake .
```

#### Post-upgrade Validation
```bash
# Verify all secrets are accessible
sudo find /var/lib/opnix/secrets -type f -exec test -r {} \; -print

# Check service integrations
sudo systemctl status caddy.service postgresql.service

# Monitor logs for issues
sudo journalctl -u opnix-secrets.service --since "1 hour ago"
```

### Configuration Migration

Follow the [migration guide](migration-guide.md). Retain references used by
previous generations and finish pending notifications before downgrading.

## Security Compliance

### Audit Requirements

#### Access Logging
- **Enable 1Password activity logging** for service accounts
- **Monitor secret access patterns** in application logs
- **Set up alerts** for unusual access patterns
- **Regular access reviews** of service account permissions

#### Compliance Standards
- **SOC 2**: Document secret management procedures
- **ISO 27001**: Include OpNix in information security management
- **PCI DSS**: Ensure proper secret handling for payment data
- **HIPAA**: Secure handling of healthcare-related secrets

#### Documentation Requirements
- **Maintain inventory** of all secrets and their purposes
- **Document access controls** and approval processes
- **Record configuration changes** and their justifications
- **Create incident response procedures** for secret compromise

This best practices guide should be regularly updated as OpNix evolves and new security threats emerge. Always follow your organization's specific security policies and compliance requirements.
