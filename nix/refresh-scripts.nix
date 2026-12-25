# Keep the executable paths explicit so checks can run the same wrappers
# without a provider account, host services or privileged filesystem access.
{
  lib,
  opnix,
  tokenFile,
  timeout,
  configFiles,
  outputDir ? null,
  outputMode ? "751",
  group ? null,
  systemctl ? null,
}: let
  home = outputDir == null;
  output =
    if home
    then ''"$HOME"''
    else lib.escapeShellArg outputDir;
  retrieve = configFile: ''
    ${lib.optionalString home "$DRY_RUN_CMD "}${opnix} secret \
      --token-file ${lib.escapeShellArg tokenFile} \
      --config ${lib.escapeShellArg configFile} \
      --output ${output} \
      --timeout ${lib.escapeShellArg timeout}'';

  refresh = ''
    ${lib.optionalString (!home) ''
      mkdir -p ${output}
      chmod ${outputMode} ${output}
    ''}
    ${import ./token-check.nix {inherit lib tokenFile group;}}
    ${lib.concatMapStringsSep "\n" retrieve configFiles}
  '';
in {
  # Home Manager embeds this fragment in a larger activation script.
  # Confine the missing-token exit to OpNix and propagate real failures.
  refresh =
    if home
    then ''
      (
        ${refresh}
      )
    ''
    else refresh;

  poll = ''
    # Stop on the first error so the EXIT trap sees the failing status.
    set -e
    ${lib.optionalString (systemctl != null) ''
      watcher_was_active=false
      if ${systemctl} is-active --quiet opnix-secrets-watcher.path; then
        ${systemctl} stop opnix-secrets-watcher.path
        watcher_was_active=true
      fi

      restore_watcher() {
        poll_status=$?
        if [ "$watcher_was_active" = true ]; then
          if ! ${systemctl} start opnix-secrets-watcher.path; then
            echo "ERROR: Failed to restore opnix-secrets-watcher.path" >&2
            if [ "$poll_status" -eq 0 ]; then
              poll_status=1
            fi
          fi
        fi
        exit "$poll_status"
      }
      trap restore_watcher EXIT
    ''}

    ${refresh}
  '';

  watcher = ''
    # Keep processing independent configs, but report the first failure.
    first_failure=0
    ${lib.concatMapStringsSep "\n" (configFile: ''
        ${retrieve configFile} || {
          result=$?
          if [ "$first_failure" -eq 0 ]; then first_failure=$result; fi
        }
      '')
      configFiles}
    exit "$first_failure"
  '';
}
