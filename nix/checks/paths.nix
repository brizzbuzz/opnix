{
  pkgs,
  src,
}: let
  resolver = import ../secret-paths.nix {
    inherit (pkgs) lib;
    outputDir = "/fixture";
  };
  rejects = path:
    !(builtins.tryEval (resolver.destination "test" {
      inherit path;
      variables = {
        loop = "{loop}";
        empty = "";
      };
    })).success;

  # This package only needs the standard library. Build the fake-provider
  # test once, then run it against each module's actual generated JSON.
  test = pkgs.runCommand "opnix-path-test" {nativeBuildInputs = [pkgs.go];} ''
    cd ${src}
    export GOCACHE=$TMPDIR/cache GOPROXY=off CGO_ENABLED=0
    go test -c -o "$out" ./internal/secrets
  '';
in {
  secrets = {
    relativeSecret = {
      reference = "op://Example/Service/password";
      path = "./nested//password";
    };
    absoluteSecret = {
      reference = "op://Example/Service/password";
      path = "/fixture/absolute";
    };
  };

  # Keep all writes in the build sandbox. Map absolute fixture paths and
  # the output root under TMPDIR; never use real user/group lookups.
  check = cfg: root:
    assert rejects "{missing}";
    assert rejects "{loop}";
    assert rejects "broken{";
    assert rejects ("file" + pkgs.lib.concatStrings (builtins.genList (_: "{empty}") 257));
    assert rejects (pkgs.lib.concatStrings (builtins.genList (_: "x") 4097)); ''
      export OPNIX_PATH_FIXTURE=$TMPDIR/fixture.json
      export OPNIX_PATH_ROOT="$TMPDIR${root}"
      jq --arg tmp "$TMPDIR" --argjson paths ${pkgs.lib.escapeShellArg (builtins.toJSON cfg.secretPaths)} '
        .secrets |= map(del(.owner,.group) | if (.path | startswith("/")) then .path = ($tmp + .path) else . end) |
        .templates |= map(del(.owner,.group) | .path = ($tmp + .path)) |
        .expected = ($paths | map_values($tmp + .))
      ' "$config_file" > "$OPNIX_PATH_FIXTURE"
      ${test} -test.run '^TestModuleSecretPaths$'
    '';
}
