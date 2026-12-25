# Configuration Reference

This document provides a comprehensive reference for all OpNix configuration options across NixOS, nix-darwin, and Home Manager.

## Table of Contents

- [NixOS/nix-darwin Configuration](#nixosnix-darwin-configuration)
- [Home Manager Configuration](#home-manager-configuration)
- [Common Options](#common-options)
- [Secret Path References](#secret-path-references)
- [Service Integration](#service-integration)
- [Advanced Configuration](#advanced-configuration)
- [Refresh outcomes and recovery](#reading-refresh-summaries)
- [Development shell environments](#development-shell-environments)

## NixOS/nix-darwin Configuration

Configure OpNix using the `services.onepassword-secrets` module:

```nix
services.onepassword-secrets = {
  # ... options
};
```

### Core Options

#### `enable`
- **Type**: `bool`
- **Default**: `false`
- **Description**: Enable 1Password secrets integration

#### `tokenFile`
- **Type**: `path`
- **Default**: `"/etc/opnix-token"`
- **Description**: Path to file containing the 1Password service account token
- **Notes**: 
  - File should contain only the token
  - Recommended permissions: `640` (readable by root and the onepassword-secrets group)
  - Use `sudo opnix token set` for the default system location

A nonempty `OP_SERVICE_ACCOUNT_TOKEN` in the refresh process takes precedence over the file. This also applies to NixOS, nix-darwin and Home Manager wrappers. Do not put a token in a Nix expression.

Without an override, a missing token file skips retrieval without an error. Home Manager continues with later activation steps; standalone service wrappers exit 0. **This is not a successful refresh.** They do not check output availability. An empty or unreadable token file is an error. Restore access and rerun the refresh before relying on the outputs.

Direct `opnix secret` exits 1 for all three token failures. After loading the configuration, it counts primary secret and template files as present, missing or unknown without reading their contents. Managed aliases are not counted. A present file may be stale or unrelated; unknown means the destination could not be established safely. No files are published or services notified by the CLI on these failures.

**Example:**
```nix
services.onepassword-secrets = {
  enable = true;
  tokenFile = "/etc/opnix-token";
};
```

#### `configFiles`
- **Type**: `listOf path`
- **Default**: `[]`
- **Description**: List of JSON configuration files containing secrets
- **Notes**: Supports multiple config files for organization. Supply literal paths, not shell-quoted strings. The wrappers pass each config, token and output path as one argument. For example, `"/etc/opnix/team config.json"` needs no extra quotes around the filename. Home Manager expands the activation user's `$HOME` for its output directory, not shell expressions embedded in configured paths.

**Example:**
```nix
services.onepassword-secrets = {
  configFiles = [
    ./database-secrets.json
    ./api-secrets.json
    ./ssl-secrets.json
  ];
};
```

#### `outputDir`
- **Type**: `str`
- **Default**: `"/var/lib/opnix/secrets"` (NixOS), `"/usr/local/var/opnix/secrets"` (nix-darwin)
- **Description**: Base directory where secrets are stored
- **Notes**: Used as fallback when secrets don't specify custom paths

#### `secretPaths`
- **Type**: `attrsOf str`
- **Default**: `{}`
- **Description**: Computed paths for declarative secrets (automatically populated)
- **Notes**: Values are runtime file paths, not secret values. OpNix creates the files during activation or service execution, after Nix evaluation has finished.

Use `secretPaths.<key>` directly. NixOS and nix-darwin now include `outputDir` for relative paths; Home Manager resolves them under `home.homeDirectory` (the activation user's `$HOME`). Absolute paths stay absolute. Accessors describe the configured file, not a symlink's target.

**Upgrade:** remove any manual `outputDir` prefix or second variable substitution around an accessor. The generated JSON and file locations have not changed. For example, with `path = "db/password";`, replace `"${cfg.outputDir}/${cfg.secretPaths.dbPassword}"` with `cfg.secretPaths.dbPassword`.

Use these paths only with consumers that read files at runtime. Do not pass an
OpNix path to `builtins.readFile`: pure evaluation cannot access the mutable
runtime file, and embedding its contents in evaluated configuration could copy
the secret into the Nix store, derivations, logs, or generation metadata.

#### `users` (NixOS only)
- **Type**: `listOf str`
- **Default**: `[]`
- **Description**: Users granted access to the **service account token** via the `onepassword-secrets` group. Prefer per-file ownership for consumers. On nix-darwin the module also installs the CLI for these users.

**Example:**
```nix
services.onepassword-secrets = {
  users = ["alice" "bob" "caddy"];
};
```

#### `groupId` (nix-darwin only)
- **Type**: `ints.between 500 1000`
- **Default**: `600`
- **Description**: Group ID for the `onepassword-secrets` group
- **Notes**: Must be an unused GID. Check existing groups with:
  ```bash
  dscl . list /Groups PrimaryGroupID | tr -s ' ' | sort -n -t ' ' -k2,2
  ```

### Declarative Secrets Configuration

#### `secrets`
- **Type**: `attrsOf secretOptions`
- **Default**: `{}`
- **Description**: Declarative secrets configuration using camelCase variable names as keys
- **Validation**: Keys must follow camelCase naming convention (e.g., `databasePassword`, not `"database/password"`)

**Example:**
```nix
services.onepassword-secrets.secrets = {
  databasePassword = {
    reference = "op://Homelab/Database/password";
    services = ["postgresql"];
  };
  sslCertificate = {
    reference = "op://Homelab/SSL/certificate";
    path = "/etc/ssl/certs/app.pem";
    owner = "caddy";
    mode = "0644";
  };
  encryptedKey = {
    reference = "op://Homelab/Keys/server.age";
    kind = "file";
    path = "/etc/keys/server.age";
  };
};
```

**Naming Rules:**
- Start with lowercase letter: `databasePassword` ✓, `DatabasePassword` ✗
- Use camelCase: `apiKey` ✓, `api_key` ✗, `api-key` ✗
- Alphanumeric only: `oauth2Token` ✓, `"oauth2-token"` ✗
- No quotes or special characters: `sslCert` ✓, `"ssl/cert"` ✗

### Secret Options

Each secret in the `secrets` attribute set supports these options:

#### `reference` (required)
- **Type**: `str`
- **Description**: 1Password reference in the format `op://Vault/Item/field` or `op://Vault/Item/Section/field`
- **Example**: `"op://Homelab/Database/password"` or `"op://Homelab/SSL Certs/example.com/cert"`

#### `kind`
- **Type**: `enum ["field" "file"]`
- **Default**: `"field"`
- **Description**: Resolve a text field or download a Document/attachment as raw bytes
- **Notes**: File references use `op://Vault/Item/filename` or `op://Vault/Item/Section/filename`; see [Binary Documents and Attachments](#binary-documents-and-attachments)

#### `path`
- **Type**: `nullOr str`
- **Default**: `null`
- **Description**: Absolute or relative file path. Relative paths use `outputDir`; null uses the secret key. See [path templates](#pathtemplate).
- **Example**: `"/etc/ssl/certs/app.pem"`

**Destination checks:** OpNix checks the entire configuration before retrieving secrets or writing files. Parent directories may be symlinks. A field or binary file may point through a final symlink to an existing regular file; OpNix updates the target and leaves the link in place. A rendered template cannot use a final symlink. Dangling links, nonregular destinations (including directories, FIFOs and sockets), and conflicting outputs are rejected. Conflicts include aliases of the same target and using one output as a parent directory of another.

**Publication:** If an existing field, binary file or rendered template is readable and its bytes match, OpNix keeps the file and its modification time. It repairs ownership and permissions in place and leaves correct managed symlinks alone. If permissions prevent comparison, OpNix attempts replacement even if the bytes might match.

For new or changed content, OpNix writes to a private temporary file in the target directory, applies ownership and mode, closes it, then renames it into place. Readers that already have the old file open keep reading that version. Reopen the path to see the replacement. For ordinary outputs, omitted owner or group settings retain the corresponding IDs of an existing file.

The process needs permission to create and rename files in the target directory, not just write access to the old file. Use trusted directories. A failed write, metadata change on the staged file, close or rename leaves that destination intact. This guarantee is per file: earlier replacements are not rolled back if another output or managed symlink fails, and OpNix does not guarantee durability after a crash. See [what remains after a failed refresh](#what-remains-after-a-failed-refresh).

**Upgrading:** Existing destinations with more than one hard link are now rejected, even through a symlink. Keep one regular file and migrate the other names to symbolic links before the next run. Otherwise writing in place can change unrelated files, while replacing one name can leave other names stale. See [sharing a secret across paths](examples/README.md#sharing-a-secret-across-paths).

#### `symlinks`
- **Type**: `listOf str`
- **Default**: `[]`
- **Description**: List of additional symlink paths that should point to this secret. OpNix replaces entries at these paths rather than following them. Reserve these paths for OpNix: an existing regular file can be replaced. Hard-linked files, directories and special files are rejected.
- **Example**: `["/etc/ssl/certs/legacy.pem" "/opt/service/ssl/cert.pem"]`

#### `variables`
- **Type**: `attrsOf str`
- **Default**: `{}`
- **Description**: Variables for path template substitution
- **Example**: 
  ```nix
  variables = {
    service = "postgresql";
    environment = "prod";
  };
  ```

#### `owner`
- **Type**: `str`
- **Default**: `"root"`
- **Description**: User who owns the secret file
- **Example**: `"caddy"`

#### `group`
- **Type**: `str`
- **Default**: `"root"`
- **Description**: Group that owns the secret file
- **Example**: `"caddy"`

#### `mode`
- **Type**: `str`
- **Default**: `"0600"`
- **Description**: File permissions in octal notation
- **Example**: `"0644"`

#### `services`
- **Type**: NixOS: `either (listOf str) (attrsOf serviceOptions)`; nix-darwin: `listOf str` (compatibility only)
- **Default**: `[]`
- **Description**: On NixOS, systemd services to manage when this secret changes
- **Notes**: Can be a simple list of service names or detailed service configuration

**Simple list example:**
```nix
services = ["caddy" "postgresql"];
```

**Advanced configuration example (NixOS only):**
```nix
services = {
  caddy = {
    restart = true;
    after = ["opnix-secrets.service"];
  };
  backup-service = {
    restart = false;
    signal = "SIGHUP";
  };
};
```

On nix-darwin, neither secret nor template lists trigger actions. See [nix-darwin retrieval](#nix-darwin-retrieval).

### Service Options

For systemd integration, the same rules apply to secrets and templates. List entries use `systemdIntegration.restartOnChange` (restart when true, reload when false). In advanced declarations NixOS supplies `restart = true` by default. In standalone JSON, an omitted or null `restart` inherits `restartOnChange`, a null `signal` means no signal, and a null `after` uses the default ordering list. A null unit entry uses the defaults.

- Within one declaration, a signal overrides `restart`, even when NixOS supplies `true`.
- When several changed outputs name the same unit, OpNix sends one request. Restart takes precedence over reload. Repeating the same signal is fine.
- Across the entire configuration, different signals for one unit, or a signal mixed with restart or reload, are errors. This includes references with and without the `.service` suffix.

**Migration:** OpNix now rejects malformed entries, unknown service options and conflicting actions before retrieving or writing secrets, even with `continueOnError`. If a service needs a signal, use the same signal on every declaration instead of mixing it with a simple list entry.

When using advanced service configuration (NixOS only), each service supports:

#### `restart`
- **Type**: `bool`
- **Default**: `true`
- **Description**: Whether to restart the service when this secret changes

#### `startOnChange`
- **Type**: `bool`
- **Default**: `false`
- **Description**: When a changed output targets an inactive unit, request a nonblocking start instead of the configured restart, reload or signal. Active units keep their configured action. Use this for [idempotent reconciliation oneshots](examples/README.md#start-a-reconciliation-oneshot-on-change).

**This can start a deliberately stopped service.** An inactive unit with a successful result does not opt in automatically. All secret and template declarations for the unit must agree; a simple list counts as false. Mixed settings fail before publication.

With change detection enabled, unchanged outputs do not trigger this start. A rejected request stays pending for retry; acceptance does not prove the job succeeded. Without change detection, each refresh counts as a change. OpNix checks each distinct consumer once per run, in unit name order, unless an earlier error stops processing. Failed and dependency-blocked units still receive recovery starts even without changes.

#### `signal`
- **Type**: `nullOr str`
- **Default**: `null`
- **Description**: Send a signal to the service’s main process instead of restarting or reloading the unit. Use `SIGHUP` only if the service handles it as a reload request.
- **Example**: `"SIGHUP"`

#### `after`
- **Type**: `listOf str`
- **Default**: `["opnix-secrets.service"]`
- **Description**: On NixOS, order this consumer after additional units when both are scheduled. With systemd integration enabled, OpNix combines the `after` lists from all secrets and templates naming the consumer, removes duplicates and sorts the additional unit names. Even `after = []` keeps the built-in `After=` and `Wants=` for `opnix-secrets.service`.

Extra entries add only `After=`. They do not start the named units or add `Wants=` or `Requires=`. Review existing lists for ordering cycles before upgrading: earlier versions ignored the extra entries.

Standalone JSON accepts and validates `after`, but the CLI does not edit systemd units or wait for dependencies. Configure ordering in the consumer's unit or drop-in.

Prefer ordering managed services with `After=opnix-secrets.service` and `Wants=opnix-secrets.service`. Avoid `Requires=opnix-secrets.service` unless the service must fail hard when OpNix fails; hard requirements can deadlock if OpNix triggers a restart while the managed service is ordered after `opnix-secrets.service`.

`opnix-secrets.service` does not automatically restart after exit status `65`
(missing, invalid, or ambiguous references) or `75` (1Password rate limiting).
These conditions require configuration repair or waiting for the provider reset
window rather than repeated systemd starts.

### Path Template Configuration

#### `pathTemplate`

NixOS only, string or `null` (default). Declarative secrets select paths as follows:

- Omitted or `null` path: use the secret key under `outputDir`, even with a template configured. This preserves existing deployments.
- `path = "";`: explicitly use `pathTemplate`. This can move the output. Check the new accessor, update consumers, refresh and verify the new file before retiring the old one. OpNix does not remove the old file.
- Nonempty path: expand that path instead. In standalone JSON an omitted or empty path uses the template, since there is no Nix key fallback.

Supply every placeholder, including `{name}`, via `variables` or `defaults`; the secret key is not an implicit variable. nix-darwin supports per-secret variables in explicit paths. Home Manager uses literal paths without variable substitution. Secret-specific variables override defaults, including in nested values. For example, with `service = "web"` and `dir = "{service}/tls"`, the path `{dir}/{service}.key` becomes `web/tls/web.key`.

Use braces only for complete, nonempty variable names. Missing names, cycles, malformed placeholders and traversal (`..`) fail validation before retrieval or writes. Each path allows up to 256 substitutions (including repeated and nested references) and 4096 expanded bytes before joining the output directory. Filesystem limits may be lower. Flatten nested values if you exceed the substitution limit.

#### `defaults`
- **Type**: `attrsOf str`
- **Default**: `{}`
- **Description**: Default values for template variables
- **Example**:
  ```nix
  defaults = {
    environment = "prod";
    service = "app";
  };
  ```

### systemd Integration

#### `systemdIntegration`
- **Type**: `systemdIntegrationOptions`
- **Default**: `{ enable = true; }`
- **Description**: Advanced systemd integration configuration

**Example:**
```nix
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  services = ["caddy" "postgresql"];
  restartOnChange = true;
  changeDetection.enable = true;
  polling = {
    enable = true;
    interval = "6h";
  };
};
```

### systemd Integration Options

#### `enable`
- **Type**: `bool`
- **Default**: `true`
- **Description**: Enable advanced systemd integration features

#### `services`
- **Type**: `listOf str`
- **Default**: `[]`
- **Description**: NixOS ordering only. For change actions, declare units on individual outputs.
- **Example**: `["caddy" "postgresql" "grafana"]`

#### `restartOnChange`
- **Type**: `bool`
- **Default**: `true`
- **Description**: Select restart rather than reload for simple lists. False selects reload, not disabled dispatch.

#### `changeDetection`
- **Type**: `changeDetectionOptions`
- **Default**: `{}`
- **Description**: Configuration for secret change detection

##### `changeDetection.enable`
- **Type**: `bool`
- **Default**: `true`
- **Description**: Enable content-based change detection

OpNix records an output's new digest only after systemd accepts all required requests for that output. A shared unit gets one request, and its result applies to every changed output that depends on it. Outputs with no service actions can be recorded immediately. With detection disabled, OpNix requests the configured actions on every run without saving digests.

Acceptance of a nonblocking request does not mean the service finished starting or loaded the new data. A failed request or status check leaves the output pending. If saving state fails, the old checkpoint remains in effect.

For example, if one unit accepts a restart and a second unit rejects it, the next refresh retries both for that output. It uses the current file, even if the value changed again or reverted before the retry. Other outputs whose requests succeeded do not need to be retried. Configure actions that are safe to repeat.

##### `changeDetection.hashFile`
- **Type**: `str`
- **Default**: `"/var/lib/opnix/secret-hashes.json"`
- **Description**: Private JSON state containing output paths, content digests and modification times. Do not share it in logs or issue reports.
- **Permissions**: OpNix tightens valid legacy files to `0600` when loaded, even if nothing changed. It stages replacements in the same directory and renames them into place. Use a trusted directory writable by the service. OpNix creates missing state directories with mode `0700` and does not change existing directories for this setting.
- **Compatibility**: Existing symlinks must resolve to a regular file with one hard link. A missing file starts a new change history. Invalid state stops change detection rather than silently resetting it. See [recovering change state](./troubleshooting.md#issue-invalid-change-state).

#### `polling`
- **Type**: `pollingOptions`
- **Default**: `{}`
- **Description**: NixOS-only automatic polling for remote 1Password changes

##### `polling.enable`
- **Type**: `bool`
- **Default**: `false`
- **Description**: Enable periodic secret retrieval through `opnix-secrets-poll.timer`

##### `polling.interval`
- **Type**: `str`
- **Default**: `"6h"`
- **Description**: A systemd time span used for both the first poll after boot and subsequent polls
- **Example**: `"30min"`

The normal boot-time `opnix-secrets.service` still retrieves secrets immediately.
Polling uses a separate repeatable oneshot and the existing content hashes, so
unchanged, acknowledged outputs normally need no action. Pending requests and recovery starts remain possible. Failed polls are recorded in
journald and are retried at the next configured interval rather than in a tight
loop. A poll stops the local path watcher only if it was active. After a successful
stop, the poll attempts to restore it on exit, including after a missing-token
skip or a retrieval error. An inactive watcher stays inactive.

Polling stops at the first failed configuration. If restoration also fails, the
poll logs the restoration error and keeps the retrieval exit code. A restoration
failure alone makes the poll fail. Check the watcher before relying on local
notifications again.

The watcher-triggered `opnix-secrets-restart.service` tries each configuration
once and now returns the first nonzero retrieval status instead of reporting
success. Suspending the watcher during a poll reduces duplicate retrievals; it
does not cancel a job already queued or prevent overlapping manual refreshes.

#### `errorHandling`
- **Type**: `errorHandlingOptions`
- **Default**: `{}`
- **Description**: Error handling and recovery configuration

##### `errorHandling.rollbackOnFailure`
- **Type**: `bool`
- **Default**: `false`
- **Description**: Reserved for future secret-file rollback handling; currently has no runtime effect
- **Notes**: This option does not roll back NixOS generations or preserve 1Password references used by older generations. Keep retired fields available through the rollback window instead.

##### `errorHandling.continueOnError`
- **Type**: `bool`
- **Default**: `true`
- **Description**: Continue processing other units after a systemd error and report a warning. If a status check fails, OpNix still tries the configured change action but does not acknowledge it. With this option disabled, the first status or dispatch error stops further requests and a state-save failure is an error. Independently accepted outputs can still be recorded.

##### `errorHandling.maxRetries`
- **Type**: Non-negative integer
- **Default**: `3` in NixOS; one attempt when omitted from standalone JSON
- **Description**: Limits attempts per systemd action, not 1Password requests. Positive values include the initial attempt: `3` allows up to two retries. Both `0` and `1` mean one attempt with no retries. Zero no longer skips dispatch.

## Home Manager Configuration

Configure OpNix using the `programs.onepassword-secrets` module:

```nix
programs.onepassword-secrets = {
  # ... options
};
```

### Home Manager Options

#### `enable`
- **Type**: `bool`
- **Default**: `false`
- **Description**: Enable 1Password secrets integration for Home Manager

#### `tokenFile`
- **Type**: `path`
- **Default**: `"/etc/opnix-token"`
- **Description**: Path to 1Password service account token file
- **Notes**: Can reference system token or use user-specific token

#### `configFiles`
- **Type**: `listOf path`
- **Default**: `[]`
- **Description**: List of JSON configuration files
- **Example**: `[./personal-secrets.json ./work-secrets.json]`

#### `secrets`
- **Type**: `attrsOf homeSecretOptions`
- **Default**: `{}`
- **Description**: Declarative secrets for Home Manager
- **Notes**: Relative paths are resolved from the home directory; absolute paths are used as-is

**Example:**
```nix
programs.onepassword-secrets.secrets = {
  sshPrivateKey = {
    reference = "op://Personal/SSH/id_ed25519";
    kind = "file";
    path = ".ssh/id_rsa";
    mode = "0600";
  };
};
```

### Home Manager Secret Options

#### `reference` (required)
- **Type**: `str`
- **Description**: 1Password reference
- **Example**: `"op://Personal/SSH/private-key"`

#### `kind`
- **Type**: `enum ["field" "file"]`
- **Default**: `"field"`
- **Description**: Resolve a text field or download a Document/attachment as raw bytes

#### `path`
- **Type**: `nullOr str`
- **Default**: `null`
- **Description**: Path for the secret file. Relative paths are resolved from the home directory; absolute paths are used as-is. If null, uses secret name
- **Example**: `".ssh/id_rsa"`

#### `owner`
- **Type**: `str`
- **Default**: `config.home.username`
- **Description**: File owner (defaults to home user)

#### `group`
- **Type**: `str`
- **Default**: `"users"` on Linux, `"staff"` on macOS
- **Description**: File group

#### `mode`
- **Type**: `str`
- **Default**: `"0600"`
- **Description**: File permissions in octal notation

## Common Options

### JSON Configuration File Format

Each file is a separate configuration. This portable example uses the invoking
account for new outputs. For a service account, set `owner` and `group` to
existing names on the target. The CLI validates those names before retrieval.

```json
{
  "secrets": [
    {
      "path": "app/password",
      "reference": "op://Example/Service/password",
      "mode": "0600"
    },
    {
      "path": "keys/server.age",
      "reference": "op://Example/Keys/server.age",
      "kind": "file",
      "mode": "0600"
    }
  ]
}
```

**Required fields:**
- `path`: Absolute or relative destination (may be omitted with a JSON `pathTemplate`)
- `reference`: 1Password reference

**Optional fields:**
- `kind`: `"field"` (default) or `"file"`
- `owner`, `group`: In standalone JSON omitted IDs preserve existing ownership on replacement. New files use the creating process and filesystem defaults. Module defaults apply to declarations, not external JSON.
- `mode`: File permissions (default: "0600")

### 1Password Reference Format

All 1Password references must follow the format:
```
op://VaultName/ItemName/FieldName
```

**Examples:**
- `op://Homelab/Database/password`
- `op://Personal/SSH-Keys/private-key`
- `op://Work/API-Tokens/github-token`

**Special fields:**
- `password`: The item's password field
- `username`: The item's username field
- `notes`: The item's notes field
- Custom field names as defined in 1Password

### Binary Documents and Attachments

Set `kind = "file"` to retrieve bytes through the 1Password SDK file API. This
supports both Document-category items and files attached to ordinary items:

```text
op://Vault/Item/filename
op://Vault/Item/Section/filename
```

Vault, item, and section selectors match an exact title or ID. Without a section,
the filename matches a Document or attachment name exactly. With a section, it
matches only attachment names in that section, never the Document. Missing or
ambiguous selectors and duplicate matching filenames fail with exit status `65`.
OpNix never falls back from field resolution to file resolution automatically.
Percent-encode special characters within individual components.

All field and file references are resolved before any secret file is written,
so a failed download leaves existing files unchanged. File contents remain raw
bytes for materialization and change detection. The 1Password SDK limits file
operations to 50 MB; larger files are not supported.

## Secret Path References

OpNix automatically generates path references that can be used in other parts of your configuration:

### System Configuration (NixOS)

```nix
services.onepassword-secrets = {
  enable = true;
  secrets = {
    sslCert = {
      reference = "op://Homelab/SSL/certificate";
      owner = "caddy";
      group = "caddy";
      mode = "0440";
      services = ["caddy"];
    };
    sslKey = {
      reference = "op://Homelab/SSL/private-key";
      owner = "caddy";
      group = "caddy";
      mode = "0400";
      services = ["caddy"];
    };
  };
};

# Caddy reads the certificate and key from these paths at runtime.
services.caddy = {
  enable = true;
  virtualHosts."example.com" = {
    extraConfig = ''
      tls ${config.services.onepassword-secrets.secretPaths.sslCert} ${config.services.onepassword-secrets.secretPaths.sslKey}
    '';
  };
};
```

### Home Manager Configuration

```nix
programs.onepassword-secrets = {
  enable = true;
  secrets.gitSigningKey = {
    reference = "op://Personal/Git/signing-key";
    path = ".ssh/git_signing_key";
    mode = "0600";
  };
};

# Git reads the private key from this path when it signs a commit.
programs.git = {
  enable = true;
  extraConfig = {
    gpg.format = "ssh";
    commit.gpgsign = true;
    user = {
      signingkey = config.programs.onepassword-secrets.secretPaths.gitSigningKey;
    };
  };
};
```

`secretPaths` cannot expose secret contents as Nix strings. Nix evaluates Home
Manager configuration before OpNix retrieves secrets, and evaluated strings are
often serialized into world-readable store paths. If an application requires an
inline value rather than a file path or runtime command, generate that
application's configuration outside the Nix store during activation or service
startup. Use [runtime templates](runtime-templates.md) for suitable formats. Substitution does not escape values.

## Service Integration

OpNix can automatically manage systemd services when secrets change:

### Basic Service Integration

**NixOS:**
```nix
services.onepassword-secrets.secrets = {
  webSslCert = {
    reference = "op://Homelab/SSL/certificate";
    services = ["caddy" "nginx"];  # Restart these services when secret changes
  };
};
```

### nix-darwin retrieval

The module installs one launchd job, `org.nixos.opnix-secrets`, to retrieve secrets and render templates. It uses nix-darwin's script wrapper to wait for the Nix store at startup. Activation itself only prints a notice; it does not wait for files to be ready.

- `RunAtLoad = true` requests a run when the job loads. This is not periodic polling or a watch for remote changes.
- `KeepAlive.SuccessfulExit = false` requests a retry after a nonzero exit. A missing token without an environment override is a warning and exits zero, so it does not trigger this retry. Restore the token and rerun retrieval.
- Standard output and errors go to `/var/log/opnix-secrets.log`.

**OpNix does not start, restart, reload, signal or order consumer jobs on macOS.** Both `secrets.<name>.services` and `templates.<name>.services` accept lists for compatibility. The module omits secret lists from generated JSON and retains template lists, but neither dispatches actions. Existing lists can be removed without changing retrieval. Arrange for consumers to wait for their files and reread them separately after a refresh.

### Advanced Service Integration (NixOS only)

```nix
services.onepassword-secrets.secrets = {
  databasePassword = {
    reference = "op://Homelab/Database/password";
    services = {
      postgresql = {
        restart = true;  # Full restart
        after = ["opnix-secrets.service"];
      };
      pgbouncer = {
        restart = false;  # Don't restart
        signal = "SIGHUP";  # Send reload signal instead
      };
    };
  };
};
```

### Global Service Dependencies

On NixOS, order units after the retrieval attempt:

```nix
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  services = ["caddy" "postgresql" "grafana"];
  restartOnChange = true;
};
```

The global list adds `After` and `Wants`, not `Requires` or a readiness check. It does not subscribe units to changes. Set `services` on the corresponding secrets or templates to request actions.

## Advanced Configuration

### Path Templates

Use templates to organize secrets systematically:

```nix
services.onepassword-secrets = {
  pathTemplate = "/etc/secrets/{service}/{environment}/{name}";
  defaults = {
    environment = "prod";
  };
  
  secrets = {
    databasePassword = {
      reference = "op://Homelab/Database/password";
      variables = {
        service = "postgresql";
        name = "databasePassword";
      };
      path = ""; # Opt in; omit to keep outputDir/databasePassword.
      # Results in: /etc/secrets/postgresql/prod/databasePassword
    };
  };
};
```

### Multiple Configuration Files

Organize secrets across multiple files:

```nix
services.onepassword-secrets = {
  configFiles = [
    ./secrets/database.json      # Database credentials
    ./secrets/api-keys.json      # API keys and tokens  
    ./secrets/ssl-certs.json     # SSL certificates
  ];
};
```

### Concurrent refreshes and timeouts

Each `opnix secret` invocation takes an OS advisory lock **before retrieval** and holds it through publication, service dispatch, checkpointing and optional status recording. This keeps a slower earlier request from overwriting a later refresh and prevents two processes from saving competing snapshots of the same change state.

- The scope is one OS account on one host, even for unrelated configurations. Boot, polling, watcher and manual root invocations share `/var/run/opnix-refresh.lock`. Other users use `.local/state/opnix/refresh.lock` under their account home. Reserve these paths; do not point outputs at them or remove a lock file to unblock a run. The kernel releases the lock when the process closes it or exits.
- A competing run waits up to 30 seconds, then exits 1 with `failure=lock_timeout` without retrieving, publishing or updating status. Wait for the other run to finish and retry. For `failure=lock`, check directory access and that the lock is an owner-only regular file owned by the invoking user.
- Each configuration in a module wrapper is a separate invocation. A waiting run still performs its own retrieval. Different users, older binaries and programs that do not take this lock are not coordinated. Do not share outputs or state across those writers.

The provider deadline defaults to **five minutes** per invocation. Set `opnix secret --timeout 10m` or the module's top-level `timeout = "10m";` on NixOS, nix-darwin or Home Manager. Use `--timeout 0` or `timeout = "0";` for the previous unlimited behavior. Module durations use whole numbers with `ms`, `s`, `m` or `h` units.

The deadline starts after locking and loading configuration. It covers client setup, output preflight, field and file retrieval and retry waits. It is cooperative: an unresponsive SDK call or local filesystem operation can delay return. Late results are rejected before publication. On `failure=timeout` (exit 1), previous files and change checkpoints remain in place. Check connectivity and retry; increase the budget for large batches if needed. The deadline does not interrupt publication, service actions or status recording. Supervisor timeouts remain independent. This option does not change `opnix env`.

### Reading refresh summaries

`opnix secret` writes diagnostics to stderr, not stdout. It reports one outcome per configuration, without logging unit names, file paths, hashes, references, values or raw provider and service errors.

- `requested` counts declared secrets and templates. `published` counts fully processed outputs, including unchanged files. It is not a count of writes. A link failure can leave a primary file updated but not counted.
- `accepted` counts distinct service requests accepted with known status. `recovery` is the subset of those starts for failed or dependency-blocked units. Acceptance does not confirm completion.
- `pending` counts known required actions that were rejected, uncertain or not attempted after an earlier dispatch error. It does not estimate work for outputs that could not be checked or services not yet planned.
- `observation_errors`, `status_errors`, `dispatch_errors` and `save_errors` count failures reading outputs for change detection, querying units, dispatching after retries and persisting state respectively. A save failure can repeat accepted actions even when pending is zero.

`refresh=partial` means the command continued after a service integration error and can exit 0. Investigate the nonzero counters and retry. `refresh=failed` includes a failure category and exits nonzero. A skipped refresh does not imply available or fresh outputs. The `env` command keeps its selected output format on stdout and reports only a count for skipped optional variables on stderr.

### What remains after a failed refresh

A file on disk may contain an older value. Neither its presence nor its modification time proves that the last refresh succeeded: OpNix also leaves the modification time alone when a successful refresh finds identical content.

| When a refresh stops | What to expect on disk |
| --- | --- |
| Validation, retrieval or template rendering fails | OpNix has not started writing this configuration. Existing outputs remain as they were. Missing outputs stay absent, including on first use. |
| A later file replacement fails | Earlier files may already contain new values. The failed replacement leaves the prior file intact or the path absent. Outputs not yet attempted retain their previous state. There is no batch rollback. |
| A managed symlink fails | The file it should point to may already be current even if the link is missing or incorrect. |

These guarantees apply to one configuration per invocation. When a module processes multiple configuration files separately, a failure in one does not undo earlier invocations.

**Recovery:** Fix the underlying error and retry the full configuration. Confirm the refresh succeeded and check each required path and its permissions before reloading consumers that need a consistent set. Do not print secret contents while troubleshooting.

**Retiring a path:** Removing or renaming a declaration does not delete its old file or managed links, even after a successful retry. Once no consumer or rollback generation needs them, remove obsolete copies and links explicitly. Revoke or rotate the underlying credential separately if access must end.

### Change Detection and Rollback Limits

Configure content-based change detection:

```nix
services.onepassword-secrets.systemdIntegration = {
  enable = true;
  changeDetection = {
    enable = true;
    hashFile = "/var/lib/opnix/secret-hashes.json";
  };
};
```

`rollbackOnFailure` is currently reserved and does not restore secret files or
roll back a NixOS generation. See
[Secret Reference Migrations and Rollback Safety](./migration-guide.md#secret-reference-migrations-and-rollback-safety)
before changing or deleting a 1Password field used by a deployed generation.

### Custom Token Locations

Use different token files for different environments:

```nix
services.onepassword-secrets = {
  tokenFile = "/run/secrets/opnix-token"; # provision before retrieval
};
```

## Development Shell Environments

OpNix can resolve 1Password secrets directly into environment variables for development tooling. This is useful for `nix develop` shells, CI jobs, or local scripting where writing secrets to disk is undesirable.

### Environment Configuration

Describe your environment in Nix (or provide JSON on the CLI):

```nix
{
  format = "shell";
  vars = [
    { name = "API_TOKEN"; reference = "op://Homelab/API/token"; }
    { name = "STATIC_VALUE"; value = "local-dev"; }
    { name = "OPTIONAL_PASSWORD"; reference = "op://Services/Database/password"; optional = true; }
  ];
}
```

#### Fields

- `vars` (required): Array of environment variable definitions.
  - `name` (required): Uppercase environment variable name.
  - `reference`: 1Password reference in the format `op://Vault/Item/field`.
  - `value`: Nonsecret literal instead of a reference, not a fallback on lookup failure.
  - `optional`: Skip the variable when resolution fails instead of raising an error.
  - `preserveWhitespace`: Keep leading/trailing whitespace in the resolved value (defaults to trimming).
- `format` (optional): Preferred output format (`shell`, `dotenv`, or `json`). Can be overridden with the CLI flag.

### CLI Usage

Compare formats without a token. In real use, stdout contains sensitive values;
send it only to a trusted consumer and check the exit status.

```sh
opnix env --config-json '{"vars":[{"name":"MODE","value":"dev"}]}' --format shell
opnix env --config-json '{"vars":[{"name":"MODE","value":"dev"}]}' --format dotenv
opnix env --config-json '{"vars":[{"name":"MODE","value":"dev"}]}' --format json
```

The command reads tokens from `OP_SERVICE_ACCOUNT_TOKEN` or `--token-file` just like `opnix secret`. Static `value` entries do not require a token.

### Devshell Integration

Use the [devshell example](examples/devshell-env.md) to import the shell from the pinned OpNix input, not from a local copy of its source.

Runtime behaviour can be tweaked with environment variables:

- `OPNIX_ENV_TOKEN_FILE`: Custom token path for devshell usage (defaults to `$HOME/.config/opnix/token` when unset).
- `OPNIX_ENV_DISABLE`: Any non-empty value skips secret resolution (useful for CI or offline work).

Recommended token workflow for devshells:

```bash
mkdir -p ~/.config/opnix
opnix token set --path ~/.config/opnix/token
chmod 600 ~/.config/opnix/token
export OPNIX_ENV_TOKEN_FILE=$HOME/.config/opnix/token
# or add the export to your shell profile/direnv
```

If the command succeeds, environment variables are exported via `eval` so subsequent shell commands can access them immediately. Errors are surfaced on stderr without terminating the shell.

## Validation and Assertions

OpNix automatically validates your configuration and provides helpful error messages:

- **File permissions**: Must be valid octal (e.g., "0644", "0600")
- **1Password references**: Must follow `op://Vault/Item/field` or `op://Vault/Item/Section/field` format
- **Path conflicts**: Prevents multiple secrets with the same output path
- **User/group existence**: Validates that specified users and groups exist
- **Configuration completeness**: Ensures at least one of `configFiles` or `secrets` is specified

## Security Considerations

### Token File Security
- Store tokens with restricted permissions (640 or 600)
- Never commit tokens to version control
- Use separate tokens for different environments
- Rotate tokens regularly

### Secret File Permissions
- Use restrictive permissions by default (0600)
- Only grant broader access when necessary (0644, 0640)
- Ensure parent directories have appropriate permissions
- Consider using dedicated users/groups for services

### Service Account Permissions
- Grant minimal required vault access
- Use separate service accounts for different environments
- Monitor service account activity
- Regularly audit vault access permissions

## Examples

See the [Examples](./examples/) directory for complete configuration examples covering common use cases.
