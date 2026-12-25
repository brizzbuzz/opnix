# Match the CLI's environment-first lookup. A missing file is nonfatal for
# module refreshes, but the wrapper has not inspected any output paths.
{
  lib,
  tokenFile,
  group ? null,
}: let
  token = lib.escapeShellArg tokenFile;
in ''
  if [ -z "''${OP_SERVICE_ACCOUNT_TOKEN:-}" ]; then
    if [ ! -f ${token} ]; then
      echo "WARNING: Refresh skipped: token file missing; output availability unknown" >&2
      echo "INFO: Run 'opnix token set' to configure the token" >&2
      exit 0
    fi

    ${lib.optionalString (group != null) ''
    chown root:${group} ${token}
    chmod 640 ${token}
  ''}
    if [ ! -r ${token} ]; then
      echo "ERROR: Refresh skipped: token file unreadable; output availability unknown" >&2
      exit 1
    fi
    if [ ! -s ${token} ]; then
      echo "ERROR: Refresh skipped: token file empty; output availability unknown" >&2
      exit 1
    fi
  fi
''
