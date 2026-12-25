{
  pkgs,
  home,
}: let
  inherit (pkgs) lib;
  special = "space 'quote' \"double\" $HOME * ; $(touch unexpected)";
  tokenFile = "./token ${special}";
  outputDir = "./output ${special}";
  configFiles = ["./first ${special}.json" "./second ${special}.json"];

  # Include argc so two invocations cannot compare equal to one longer call.
  fake = pkgs.writeShellScriptBin "opnix" ''
    printf '%s\0' opnix "$#" "$@" >> actual
  '';
  scripts = options:
    import ../refresh-scripts.nix ({
        inherit lib tokenFile configFiles;
        timeout = "5m";
        opnix = "${fake}/bin/opnix";
      }
      // options);
  system = mode:
    scripts {
      inherit outputDir;
      outputMode = mode;
      group = "onepassword-secrets";
    };
  dev = import ../devshell.nix {
    inherit pkgs;
    buildOpnix = fake;
    opnixEnvConfig = builtins.head configFiles;
    opnixEnvTokenFile = tokenFile;
  };
  wrapper = name: body:
    pkgs.writeShellScript name ''
      set -eu
      mkdir() { printf '%s\0' mkdir "$#" "$@" >> actual; }
      chmod() { printf '%s\0' chmod "$#" "$@" >> actual; }
      chown() { printf '%s\0' chown "$#" "$@" >> actual; }
      ${body}
    '';
in
  pkgs.runCommand "opnix-wrapper-arguments" {
    inherit tokenFile outputDir;
    first = builtins.head configFiles;
    second = builtins.elemAt configFiles 1;
    homeDir = "./home ${special}";
  } ''
    unset OP_SERVICE_ACCOUNT_TOKEN OPNIX_ENV_TOKEN_FILE OPNIX_ENV_DISABLE
    export HOME="$PWD/$homeDir" DRY_RUN_CMD=""
    mkdir -p "$HOME" "$outputDir"
    echo synthetic > "$tokenFile"
    touch "$first" "$second"

    expect() {
      local command=$1
      shift
      printf '%s\0' "$command" "$#" "$@" >> expected
    }
    check() {
      : > actual
      "$1"
      test ! -e unexpected
      cmp expected actual || {
        echo "Unexpected arguments from $1" >&2
        diff -u <(tr '\0' '\n' < expected) <(tr '\0' '\n' < actual)
        exit 1
      }
      : > expected
    }
    retrievals() {
      for config in "$first" "$second"; do
        expect opnix secret --token-file "$tokenFile" --config "$config" --output "$1" --timeout 5m
      done
    }
    refresh() {
      expect mkdir -p "$outputDir"
      expect chmod "$1" "$outputDir"
      expect chown root:onepassword-secrets "$tokenFile"
      expect chmod 640 "$tokenFile"
      retrievals "$outputDir"
    }

    refresh 751
    check ${wrapper "boot" (system "751").refresh}
    refresh 750
    check ${wrapper "darwin" (system "750").refresh}
    refresh 751
    check ${wrapper "poll" (system "751").poll}
    retrievals "$outputDir"
    check ${wrapper "watcher" (system "751").watcher}

    ${lib.concatMapStringsSep "\n" (path: "expect mkdir -p ${lib.escapeShellArg (builtins.dirOf path)}")
      (lib.attrValues home.programs.onepassword-secrets.secretPaths)}
    check ${wrapper "home-dirs" home.home.activation.createOpnixDirs}
    retrievals "$HOME"
    check ${wrapper "home-refresh" (scripts {}).refresh}

    expect opnix env --config "$first" --format shell --token-file "$tokenFile"
    check ${wrapper "dev-shell" dev.shellHook}
    touch "$out"
  ''
