{
  pkgs,
  nixpkgs,
  system,
  buildOpnix,
  paths ?
    import ./checks/paths.nix {
      inherit pkgs;
      inherit (buildOpnix) src;
    },
}:
{
  refresh = import ./checks/refresh.nix {inherit pkgs;};
  polling = import ./checks/polling.nix {inherit pkgs;};

  # Run tests
  go-tests = pkgs.buildGoModule {
    pname = "opnix-go-tests";
    inherit (buildOpnix) src version vendorHash;

    checkPhase = ''
      go test ./...
    '';

    installPhase = "touch $out";
  };

  # Run golangci-lint
  go-lint = pkgs.buildGoModule {
    pname = "opnix-go-lint";
    inherit (buildOpnix) src version vendorHash;

    nativeBuildInputs = [pkgs.golangci-lint];

    buildPhase = ''
      export GOLANGCI_LINT_CACHE=$TMPDIR/golangci-lint
      export XDG_CACHE_HOME=$TMPDIR/cache

      mkdir -p $GOLANGCI_LINT_CACHE
      mkdir -p $XDG_CACHE_HOME

      ${
        let
          cfg = ''
            version: "2"
            linters:
              default: standard
              settings:
                errcheck:
                  exclude-functions:
                    - fmt.Fprintf
              exclusions:
                rules:
                  - path: ".*_test\\.go$"
                    linters:
                      - errcheck
          '';
        in "echo -n '${cfg}' >> .golangci.yaml"
      }
    '';

    checkPhase = ''
      golangci-lint run --allow-parallel-runners \
        --timeout=5m \
        --max-same-issues=20 \
        ./...
    '';

    installPhase = "touch $out";
  };

  # Check nix formatting
  nix-fmt-check =
    pkgs.runCommand "opnix-nix-fmt-check"
    {
      nativeBuildInputs = [pkgs.alejandra];
      inherit (buildOpnix) src;
    } ''
      cp -r $src/* .
      alejandra --check .
      touch $out
    '';
}
// (let
  lib = pkgs.lib;
  hmLib = lib.extend (_: _: {
    hm.dag = {
      entryBefore = _: value: value;
      entryAfter = _: value: value;
    };
  });
  hmConfig =
    (hmLib.evalModules {
      specialArgs = {inherit pkgs;};
      modules = [
        ./hm-module.nix
        {
          options = {
            home.homeDirectory = lib.mkOption {type = lib.types.str;};
            home.username = lib.mkOption {type = lib.types.str;};
            home.packages = lib.mkOption {
              type = lib.types.listOf lib.types.package;
              default = [];
            };
            home.activation = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = {};
            };
            assertions = lib.mkOption {
              type = lib.types.listOf lib.types.anything;
              default = [];
            };
          };
          config = {
            home.homeDirectory = "/home/opnix-test";
            home.username = "opnix-test";
            programs.onepassword-secrets = {
              enable = true;
              secrets =
                paths.secrets
                // {
                  quotedSecret = {
                    reference = "op://Example/Service/password";
                    path = ".config/space 'quote' $HOME ; $(touch unexpected)/key";
                  };
                  defaultSecret.reference = "op://Example/Service/password";
                  fileSecret = {
                    reference = "op://Example/Document/archive.bin";
                    kind = "file";
                  };
                };
              templates.appConfig = {
                path = ".config/app.conf";
                content = "password=${hmConfig.programs.onepassword-secrets.placeholder.defaultSecret}";
              };
            };
          };
        }
      ];
    }).config;
  darwinConfig =
    (lib.evalModules {
      specialArgs = {inherit pkgs;};
      modules = [
        ./darwin-module.nix
        {
          options = {
            assertions = lib.mkOption {
              type = lib.types.listOf lib.types.anything;
              default = [];
            };
            users.knownGroups = lib.mkOption {
              type = lib.types.listOf lib.types.str;
              default = [];
            };
            users.groups = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = {};
            };
            users.users = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = {};
            };
            launchd.daemons = lib.mkOption {
              type = lib.types.attrsOf lib.types.anything;
              default = {};
            };
            system.activationScripts.extraActivation.text = lib.mkOption {
              type = lib.types.str;
              default = "";
            };
          };
          config.services.onepassword-secrets = {
            enable = true;
            secrets =
              paths.secrets
              // {
                expandedSecret = {
                  reference = "op://Example/Service/password";
                  path = "{prefix}/{key}";
                  variables = {
                    prefix = "nested";
                    key = "token";
                  };
                };
                defaultSecret = {
                  reference = "op://Example/Service/password";
                  services = ["com.example.consumer"];
                };
                fileSecret = {
                  reference = "op://Example/Document/archive.bin";
                  kind = "file";
                };
              };
            templates.appConfig = {
              path = "app.conf";
              content = "password=${darwinConfig.services.onepassword-secrets.placeholder.defaultSecret}";
              services = ["com.example.app"];
            };
          };
        }
      ];
    }).config;
in {
  wrapper-arguments = import ./checks/arguments.nix {
    inherit pkgs;
    home = hmConfig;
  };
  hm-module-evaluation =
    assert !(hmConfig.programs.onepassword-secrets.placeholder ? fileSecret);
    assert hmConfig.programs.onepassword-secrets.placeholder.defaultSecret == "<OPNIX:7ab73f276766e0ae10ed5dbd2bad50a3db7dda14a35a05a91df135dd3769adfa>";
    assert hmConfig.programs.onepassword-secrets.templatePaths.appConfig == "/home/opnix-test/.config/app.conf";
    assert hmConfig.programs.onepassword-secrets.secrets.defaultSecret.kind == "field";
    assert hmConfig.programs.onepassword-secrets.secrets.fileSecret.kind == "file";
      pkgs.runCommand "opnix-hm-module-evaluation" {
        nativeBuildInputs = [pkgs.jq];
        moduleScript = hmConfig.home.activation.retrieveOpnixSecrets;
      } ''
        config_file=$(printf '%s\n' "$moduleScript" | grep -o '/nix/store/[^ ]*-hm-opnix-declarative-secrets.json' | head -n1)
        jq -e --arg marker '<OPNIX:${builtins.hashString "sha256" "defaultSecret"}>' '
          any(.secrets[]; .name == "defaultSecret" and .kind == "field" and .reference == "op://Example/Service/password") and
          any(.secrets[]; .name == "fileSecret" and .kind == "file") and
          any(.templates[]; .name == "appConfig" and .path == "/home/opnix-test/.config/app.conf" and .content == ("password=" + $marker) and .owner == "opnix-test" and .group == "${
          if pkgs.stdenv.hostPlatform.isDarwin
          then "staff"
          else "users"
        }" and .mode == "0600")
        ' "$config_file" >/dev/null
        ${paths.check hmConfig.programs.onepassword-secrets hmConfig.home.homeDirectory}
        touch $out
      '';

  darwin-module-evaluation =
    assert !(darwinConfig.services.onepassword-secrets.placeholder ? fileSecret);
    assert darwinConfig.services.onepassword-secrets.placeholder.defaultSecret == "<OPNIX:7ab73f276766e0ae10ed5dbd2bad50a3db7dda14a35a05a91df135dd3769adfa>";
    assert darwinConfig.services.onepassword-secrets.templatePaths.appConfig == "/usr/local/var/opnix/secrets/app.conf";
    assert darwinConfig.services.onepassword-secrets.secrets.defaultSecret.kind == "field";
    assert darwinConfig.services.onepassword-secrets.secrets.fileSecret.kind == "file";
    assert darwinConfig.services.onepassword-secrets.secrets.defaultSecret.services == ["com.example.consumer"];
    assert darwinConfig.services.onepassword-secrets.templates.appConfig.services == ["com.example.app"];
    assert builtins.attrNames darwinConfig.launchd.daemons == ["opnix-secrets"];
    # Let nix-darwin wrap the script with its wait-for-store startup guard.
    assert darwinConfig.launchd.daemons.opnix-secrets.script != "";
    assert !(darwinConfig.launchd.daemons.opnix-secrets.serviceConfig ? ProgramArguments);
    assert darwinConfig.launchd.daemons.opnix-secrets.serviceConfig.Label == "org.nixos.opnix-secrets";
    assert darwinConfig.launchd.daemons.opnix-secrets.serviceConfig.RunAtLoad;
    assert darwinConfig.launchd.daemons.opnix-secrets.serviceConfig.KeepAlive.SuccessfulExit == false;
    assert darwinConfig.launchd.daemons.opnix-secrets.serviceConfig.StandardErrorPath == "/var/log/opnix-secrets.log";
    assert darwinConfig.launchd.daemons.opnix-secrets.serviceConfig.StandardOutPath == "/var/log/opnix-secrets.log";
      pkgs.runCommand "opnix-darwin-module-evaluation" {
        nativeBuildInputs = [pkgs.jq];
        moduleScript = darwinConfig.launchd.daemons.opnix-secrets.script;
      } ''
        config_file=$(printf '%s\n' "$moduleScript" | grep -o '/nix/store/[^ ]*-opnix-declarative-secrets.json' | head -n1)
        jq -e --arg marker '<OPNIX:${builtins.hashString "sha256" "defaultSecret"}>' '
          any(.secrets[]; .name == "defaultSecret" and .kind == "field" and .reference == "op://Example/Service/password") and
          any(.secrets[]; .name == "fileSecret" and .kind == "file") and
          (has("systemdIntegration") | not) and
          all(.secrets[]; has("services") | not) and
          any(.templates[]; .name == "appConfig" and .path == "/usr/local/var/opnix/secrets/app.conf" and .content == ("password=" + $marker) and .owner == "root" and .group == "root" and .mode == "0600" and .services == ["com.example.app"])
        ' "$config_file" >/dev/null
        ${paths.check darwinConfig.services.onepassword-secrets darwinConfig.services.onepassword-secrets.outputDir}
        touch $out
      '';
})
// pkgs.lib.optionalAttrs pkgs.stdenv.hostPlatform.isLinux (let
  nixosConfig = polling:
    (nixpkgs.lib.nixosSystem {
      inherit system;
      modules = [
        ./module.nix
        ({config, ...}: {
          system.stateVersion = "26.05";
          services.onepassword-secrets = {
            enable = true;
            pathTemplate = "{dir}/{key}";
            defaults = {
              dir = "{service}/tls";
              service = "web";
              key = "default";
            };
            secrets =
              paths.secrets
              // {
                fallbackSecret = {
                  reference = "op://Example/Service/password";
                  path = "";
                  variables = {
                    service = "api";
                    key = "cert";
                  };
                };
                explicitSecret = {
                  reference = "op://Example/Service/password";
                  path = "{dir}/{service}/{key}";
                };
                testSecret = {
                  reference = "op://Example/Service/password";
                  services.example = {};
                  services.shared.startOnChange = true;
                  services.shared.after = ["z.service" "common.target" "opnix-secrets.service"];
                };
                testFile = {
                  reference = "op://Example/Document/archive.bin";
                  kind = "file";
                  services = ["example" "listOnly"];
                };
              };
            templates.appConfig = {
              path = "app.conf";
              content = "password=${config.services.onepassword-secrets.placeholder.testSecret}";
              services.example = {};
              services.shared.startOnChange = true;
              services.shared.after = ["common.target" "a.service" "a.service"];
              services.emptyOrder.after = [];
            };
            systemdIntegration.services = ["globalOnly" "shared"];
            timeout =
              if polling.enable or false
              then "10m"
              else "5m";
            systemdIntegration.polling = polling;
          };
        })
      ];
    }).config;

  defaultPollingConfig = nixosConfig {};
  checkOrdering = name: extra: let
    unit = defaultPollingConfig.systemd.services.${name};
  in
    unit.after
    == ["opnix-secrets.service"] ++ extra
    && unit.wants == ["opnix-secrets.service"]
    && unit.requires == [];
  enabledPollingConfig = nixosConfig {
    enable = true;
    interval = "45min";
  };
in {
  module-evaluation =
    assert defaultPollingConfig.services.onepassword-secrets.secretPaths.testSecret == "/var/lib/opnix/secrets/testSecret";
    assert defaultPollingConfig.services.onepassword-secrets.secretPaths.fallbackSecret == "/var/lib/opnix/secrets/api/tls/cert";
    assert defaultPollingConfig.services.onepassword-secrets.secretPaths.explicitSecret == "/var/lib/opnix/secrets/web/tls/web/default";
    assert !(defaultPollingConfig.services.onepassword-secrets.placeholder ? testFile);
    assert defaultPollingConfig.services.onepassword-secrets.placeholder.testSecret == "<OPNIX:36f0f4b6056ac4d0a4b7dbb7c94597c1d44c9d6c84dc370121deedbde5049560>";
    assert defaultPollingConfig.services.onepassword-secrets.templatePaths.appConfig == "/var/lib/opnix/secrets/app.conf";
    assert checkOrdering "shared" ["a.service" "common.target" "z.service"];
    assert builtins.all (name: checkOrdering name []) ["example" "listOnly" "globalOnly" "emptyOrder"];
    # The CLI owns state creation; the wrapper must not chmod the configured parent.
    assert !(nixpkgs.lib.hasInfix defaultPollingConfig.services.onepassword-secrets.systemdIntegration.changeDetection.hashFile defaultPollingConfig.systemd.services.opnix-secrets.script);
    assert !(defaultPollingConfig.systemd.services ? opnix-secrets-poll);
    assert !(defaultPollingConfig.systemd.timers ? opnix-secrets-poll);
    assert defaultPollingConfig.services.onepassword-secrets.secrets.testSecret.kind == "field";
    assert defaultPollingConfig.services.onepassword-secrets.secrets.testFile.kind == "file";
    assert builtins.all (name: nixpkgs.lib.hasInfix "--timeout 10m" enabledPollingConfig.systemd.services.${name}.script) ["opnix-secrets" "opnix-secrets-poll" "opnix-secrets-restart"];
    assert enabledPollingConfig.systemd.services.opnix-secrets-poll.serviceConfig.Type == "oneshot";
    assert !(enabledPollingConfig.systemd.services.opnix-secrets-poll.serviceConfig ? RemainAfterExit);
    assert enabledPollingConfig.systemd.paths.opnix-secrets-watcher.pathConfig.Unit == "opnix-secrets-restart.service";
    assert enabledPollingConfig.systemd.timers.opnix-secrets-poll.timerConfig.OnActiveSec == "45min";
    assert enabledPollingConfig.systemd.timers.opnix-secrets-poll.timerConfig.OnUnitActiveSec == "45min";
    assert enabledPollingConfig.systemd.timers.opnix-secrets-poll.timerConfig.Unit == "opnix-secrets-poll.service";
      pkgs.runCommand "opnix-module-evaluation" {
        nativeBuildInputs = [pkgs.jq];
        moduleScript = defaultPollingConfig.systemd.services.opnix-secrets.script;
      } ''
        config_file=$(printf '%s\n' "$moduleScript" | grep -o '/nix/store/[^ ]*-opnix-declarative-secrets.json' | head -n1)
        jq -e --arg marker '<OPNIX:${builtins.hashString "sha256" "testSecret"}>' '
          any(.secrets[]; .name == "testSecret" and .kind == "field" and .reference == "op://Example/Service/password") and
          any(.secrets[]; .name == "testFile" and .kind == "file" and .services == ["example","listOnly"]) and
          ([.secrets[], .templates[]] | map(select(.name == "testSecret" or .name == "appConfig") | .services.example) |
            all(. == {"restart":true,"startOnChange":false,"signal":null,"after":["opnix-secrets.service"]})) and
          any(.secrets[]; .name == "testSecret" and .services.shared.startOnChange == true) and
          any(.templates[]; .name == "appConfig" and .services.shared.startOnChange == true) and
          any(.templates[]; .name == "appConfig" and .path == "/var/lib/opnix/secrets/app.conf" and .content == ("password=" + $marker) and .owner == "root" and .group == "root" and .mode == "0600" and .services.example.restart == true)
        ' "$config_file" >/dev/null
        ${paths.check defaultPollingConfig.services.onepassword-secrets defaultPollingConfig.services.onepassword-secrets.outputDir}
        touch $out
      '';
})
