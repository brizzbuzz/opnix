lib:
lib.mkOption {
  type = lib.types.strMatching "0|([0-9]+(ms|s|m|h))+";
  default = "5m";
  example = "10m";
  description = "Provider deadline per configuration, including retries. Set to \"0\" to disable it. Lock acquisition and publication are separate.";
}
