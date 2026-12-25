{pkgs}: let
  inherit (pkgs) lib;
  opnix = pkgs.writeShellScript "fake-opnix" ''
    set -eu
    test "$1 $2 $3 $4 $5 $6" = "secret --token-file ./fixture-token --config ./fixture.json --output"
    test "$7" = "$expectedOutput"
    test "$8 $9" = "--timeout 5m"
    echo called >> calls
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
    '';
  system = {
    outputDir = "./outputs";
    group = "onepassword-secrets";
  };
in
  pkgs.runCommand "opnix-refresh-check" {} ''
    export DRY_RUN_CMD=""
    runWrapper() {
      local expected=$1 actual=0
      : > calls
      "$script" >stdout 2>stderr || actual=$?
      test "$actual" = "$expected"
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

    checkRefresh ${wrapper "home-manager" {}} "$HOME"
    : > calls
    OP_SERVICE_ACCOUNT_TOKEN=synthetic DRY_RUN_CMD=echo ${wrapper "home-manager" {}} >stdout
    test ! -s calls
    grep -Fq -- '--output' stdout
    checkRefresh ${wrapper "nixos" system} ./outputs
    checkRefresh ${wrapper "darwin" (system // {outputMode = "750";})} ./outputs
    touch "$out"
  ''
