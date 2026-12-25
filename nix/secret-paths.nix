{
  lib,
  outputDir,
  defaults ? {},
  pathTemplate ? null,
}: let
  # Preserve the deployed JSON: null selects the key, "" requests the
  # CLI fallback. Keep variables unexpanded here for runtime validation.
  input = name: secret:
    if secret.path == null
    then name
    else secret.path;

  # Mirror validation.ResolvePath for consumers at evaluation time. Carry
  # one budget through nested and sibling substitutions, including empty ones.
  expand = variables: let
    append = state: text: let
      result = state.text + text;
    in
      if builtins.stringLength result > 4096
      then throw "OpNix: expanded secret path exceeds 4096 bytes"
      else state // {text = result;};
    visit = active: state: text:
      builtins.foldl' (
        acc: part:
          if builtins.isString part
          then
            if lib.hasInfix "{" part || lib.hasInfix "}" part
            then throw "OpNix: malformed path variable"
            else append acc part
          else let
            key = builtins.head part;
          in
            if acc.remaining == 0
            then throw "OpNix: path exceeds 256 substitutions"
            else if builtins.elem key active
            then throw "OpNix: cyclic path variable {${key}}"
            else
              visit ([key] ++ active) (acc // {remaining = acc.remaining - 1;})
              (variables.${key} or (throw "OpNix: missing path variable {${key}}"))
      )
      state (builtins.split "[{]([^{}]+)[}]" text);
  in
    text:
      (visit [] {
          text = "";
          remaining = 256;
        }
        text).text;

  destination = name: secret: let
    raw = input name secret;
    pattern =
      if raw != ""
      then raw
      else if pathTemplate != null
      then pathTemplate
      else throw "OpNix: empty path without pathTemplate";
    path = expand (defaults // (secret.variables or {})) pattern;
    joined = "${outputDir}/${path}";
    parts = builtins.filter (p: p != "" && p != ".") (lib.splitString "/" joined);
  in
    if path == "" || lib.hasInfix ".." path
    then throw "OpNix: invalid expanded secret path"
    else if lib.hasPrefix "/" path
    then path
    else lib.optionalString (lib.hasPrefix "/" joined) "/" + lib.concatStringsSep "/" parts;
in {
  inherit input destination;
}
