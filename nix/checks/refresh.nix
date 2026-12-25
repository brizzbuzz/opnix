{pkgs}: let
  inherit (pkgs) lib;
  opnix = pkgs.writeShellScript "fake-opnix" ''
    set -eu
    test "$1 $2 $3 $4 $5 $6" = "secret --token-file ./fixture-token --config ./fixture.json --output"
    test "$7" = "$expectedOutput"
    test "$8 $9" = "--timeout 5m"
    echo called >> calls
    exit "''${fixtureStatus:-0}"
  '';
  wrapper = name: options: let
    scripts = import ../refresh-scripts.nix ({
        inherit lib opnix;
        tokenFile = "./fixture-token";
        timeout = "5m";
        configFiles = ["./fixture.json"];
      }
      // options);
  in
    pkgs.writeShellScript name ''
      set -eu
      chown() { :; }
      chmod() { :; }
      ${scripts.refresh}
      echo activated > later-step
    '';
  system = {
    outputDir = "./outputs";
    group = "onepassword-secrets";
  };
in
  pkgs.runCommand "opnix-refresh-check" {} ''
    export DRY_RUN_CMD=""
    homeScript=${wrapper "home-manager" {}}
    runWrapper() {
      local expected=$1 actual=0
      : > calls
      : > later-step
      "$script" >stdout 2>stderr || actual=$?
      test "$actual" = "$expected"
      if [ "$script" = "$homeScript" ]; then
        if [ "$expected" = 0 ]; then
          test "$(<later-step)" = activated || {
            echo "Home Manager skipped the later activation step" >&2
            exit 1
          }
        else
          test ! -s later-step
        fi
      fi
    }

    checkRefresh() {
      local script=$1
      export expectedOutput=$2
      unset OP_SERVICE_ACCOUNT_TOKEN
      runWrapper 0
      grep -Fq "Refresh skipped: token file missing; output availability unknown" stderr
      test ! -s calls

      touch fixture-token
      runWrapper 1
      grep -Fq "token file empty" stderr
      test ! -s calls

      echo synthetic > fixture-token
      chmod 000 fixture-token
      if [ ! -r fixture-token ]; then
        runWrapper 1
        grep -Fq "token file unreadable" stderr
        test ! -s calls
      fi
      chmod 600 fixture-token
      runWrapper 0
      test "$(<calls)" = called
      rm fixture-token

      export OP_SERVICE_ACCOUNT_TOKEN=synthetic-override
      runWrapper 0
      test "$(<calls)" = called
      test ! -s stderr
    }

    script=$homeScript
    checkRefresh "$script" "$HOME"
    OP_SERVICE_ACCOUNT_TOKEN=synthetic fixtureStatus=75 runWrapper 75
    test "$(<calls)" = called
    OP_SERVICE_ACCOUNT_TOKEN=synthetic DRY_RUN_CMD=echo runWrapper 0
    test ! -s calls
    grep -Fq -- '--output' stdout
    checkRefresh ${wrapper "nixos" system} ./outputs
    checkRefresh ${wrapper "darwin" (system // {outputMode = "750";})} ./outputs
    touch "$out"
  ''
