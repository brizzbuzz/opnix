# Run each generated script in a separate shell so its EXIT trap and errexit
# behave normally even when the parent expects a nonzero status.
prepareScript() {
  printf '%s\n' "$1" | awk '
    { gsub("/etc/opnix-token", "./absent-token")
      gsub("/var/lib/opnix/secrets", "./poll-outputs")
      gsub("/nix/store/[^ ]+/bin/systemctl", "fakeSystemctl")
      gsub("/nix/store/[^ ]+/bin/opnix secret", "fakeRefresh")
      print }
  ' > "$2"
  grep -q fakeRefresh "$2"
  if grep -Eq 'systemctl|opnix secret|/etc/opnix-token|/var/lib/opnix' "$2"; then exit 1; fi
}
prepareScript "$pollScript" poll
prepareScript "$watcherScript" watcher

checkSequence() {
  local script=$1 scenario=$2 expected=$3 sequence=$4 actual=0
  : > trace
  bash -u -s -- "$script" "$scenario" >stdout 2>stderr <<'FAKES' || actual=$?
scenario=$2
export OP_SERVICE_ACCOUNT_TOKEN=synthetic
if [ "$scenario" = missing ]; then unset OP_SERVICE_ACCOUNT_TOKEN; fi
fakeSystemctl() {
  case "$*" in
    "is-active --quiet opnix-secrets-watcher.path")
      echo probe >> trace
      case "$scenario" in inactive|inactive-failure) return 3 ;; esac ;;
    "stop opnix-secrets-watcher.path")
      echo stop >> trace
      if [ "$scenario" = stop-failure ]; then return 5; fi ;;
    "start opnix-secrets-watcher.path")
      echo restore >> trace
      case "$scenario" in restore-failure|both) return 7 ;; esac ;;
    *) exit 99 ;;
  esac
}
fakeRefresh() {
  case "$4" in
    *-poll-fixture.json)
      echo external >> trace
      case "$scenario" in first-failure|inactive-failure|both) return 65 ;; esac ;;
    *-opnix-declarative-secrets.json)
      echo declarative >> trace
      case "$scenario" in last-failure|both) return 75 ;; esac ;;
    *) exit 98 ;;
  esac
}
source "./$1"
FAKES
  local got
  got=$(paste -sd ' ' trace)
  if [ "$actual" != "$expected" ] || [ "$got" != "$sequence" ]; then
    echo "$script/$scenario: exit $actual [$got], expected $expected [$sequence]" >&2
    exit 1
  fi
  if [ "$script" = poll ]; then
    case "$scenario" in
      restore-failure|both) grep -q 'Failed to restore opnix-secrets-watcher.path' stderr ;;
      missing) grep -q 'Refresh skipped' stderr ;;
    esac
  fi
}

checkSequence poll success 0 'probe stop external declarative restore'
checkSequence poll first-failure 65 'probe stop external restore'
checkSequence poll last-failure 75 'probe stop external declarative restore'
checkSequence poll missing 0 'probe stop restore'
checkSequence poll inactive 0 'probe external declarative'
checkSequence poll inactive-failure 65 'probe external'
checkSequence poll stop-failure 5 'probe stop'
checkSequence poll restore-failure 1 'probe stop external declarative restore'
checkSequence poll both 65 'probe stop external restore'
checkSequence watcher success 0 'external declarative'
checkSequence watcher first-failure 65 'external declarative'
checkSequence watcher last-failure 75 'external declarative'
checkSequence watcher both 65 'external declarative'
