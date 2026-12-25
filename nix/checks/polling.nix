{pkgs}: let
  systemctl = pkgs.writeShellScript "fake-systemctl" ''
    case "$*" in
      "is-active --quiet opnix-secrets-watcher.path")
        echo probe >> trace
        case "$scenario" in inactive|inactive-failure) exit 3 ;; esac ;;
      "stop opnix-secrets-watcher.path")
        echo stop >> trace
        if [ "$scenario" = stop-failure ]; then exit 5; fi ;;
      "start opnix-secrets-watcher.path")
        echo restore >> trace
        case "$scenario" in restore-failure|both) exit 7 ;; esac ;;
      *) exit 99 ;;
    esac
  '';
  opnix = pkgs.writeShellScript "fake-opnix" ''
    if [ "$8 $9" != "--timeout 10m" ]; then exit 97; fi
    case "$5" in
      external.json)
        echo external >> trace
        case "$scenario" in first-failure|inactive-failure|both) exit 65 ;; esac ;;
      declarative.json)
        echo declarative >> trace
        case "$scenario" in last-failure|both) exit 75 ;; esac ;;
      *) exit 98 ;;
    esac
  '';
  makeScripts = systemctl:
    import ../refresh-scripts.nix {
      inherit (pkgs) lib;
      inherit opnix systemctl;
      tokenFile = "./absent-token";
      timeout = "10m";
      outputDir = "./poll-outputs";
      group = "onepassword-secrets";
      configFiles = ["external.json" "declarative.json"];
    };
  scripts = makeScripts systemctl;
in
  pkgs.runCommand "opnix-polling-check" {
    poll = pkgs.writeShellScript "poll" scripts.poll;
    unmonitored = pkgs.writeShellScript "poll-no-watcher" (makeScripts null).poll;
    watcher = pkgs.writeShellScript "watcher" scripts.watcher;
  } ''
    checkSequence() {
      local script=$1 expected=$3 sequence=$4 actual=0
      export scenario=$2 OP_SERVICE_ACCOUNT_TOKEN=synthetic
      if [ "$scenario" = missing ]; then unset OP_SERVICE_ACCOUNT_TOKEN; fi
      : > trace
      # A separate process preserves errexit and the EXIT trap on failures.
      "$script" >stdout 2>stderr || actual=$?
      local got
      got=$(paste -sd ' ' trace)
      if [ "$actual" != "$expected" ] || [ "$got" != "$sequence" ]; then
        echo "$script/$scenario: exit $actual [$got], expected $expected [$sequence]" >&2
        exit 1
      fi
      if [ "$script" = "$poll" ]; then
        case "$scenario" in
          restore-failure|both) grep -q 'Failed to restore opnix-secrets-watcher.path' stderr ;;
          missing) grep -q 'Refresh skipped' stderr ;;
        esac
      fi
    }

    checkSequence "$poll" success 0 'probe stop external declarative restore'
    checkSequence "$poll" first-failure 65 'probe stop external restore'
    checkSequence "$poll" last-failure 75 'probe stop external declarative restore'
    checkSequence "$poll" missing 0 'probe stop restore'
    checkSequence "$poll" inactive 0 'probe external declarative'
    checkSequence "$poll" inactive-failure 65 'probe external'
    checkSequence "$poll" stop-failure 5 'probe stop'
    checkSequence "$poll" restore-failure 1 'probe stop external declarative restore'
    checkSequence "$poll" both 65 'probe stop external restore'
    checkSequence "$unmonitored" success 0 'external declarative'
    checkSequence "$watcher" success 0 'external declarative'
    checkSequence "$watcher" first-failure 65 'external declarative'
    checkSequence "$watcher" last-failure 75 'external declarative'
    checkSequence "$watcher" both 65 'external declarative'
    touch "$out"
  ''
