# Exercise the generated wrapper with local fixtures and a fake CLI.
printf '%s\n' "$moduleScript" | awk '
  { gsub("/etc/opnix-token", "./fixture-token")
    gsub("/usr/local/var/opnix/secrets|/var/lib/opnix/secrets", "./outputs")
    gsub("/nix/store/[^ ]+/bin/opnix secret", "fakeRefresh")
    print }
' > wrapper
grep -q fakeRefresh wrapper
if grep -q '/bin/opnix' wrapper; then exit 1; fi
runWrapper() {
  local expected=$1 actual=0
  (
    export DRY_RUN_CMD=""
    chown() { :; }
    chmod() { :; }
    fakeRefresh() { touch called; }
    source ./wrapper
  ) >stdout 2>stderr || actual=$?
  test "$actual" = "$expected"
}
unset OP_SERVICE_ACCOUNT_TOKEN
runWrapper 0
grep -Fq "Refresh skipped: token file missing; output availability unknown" stderr
test ! -e called
touch fixture-token
runWrapper 1
grep -Fq "token file empty" stderr
test ! -e called
echo synthetic > fixture-token
chmod 000 fixture-token
if [ ! -r fixture-token ]; then
  runWrapper 1
  grep -Fq "token file unreadable" stderr
  test ! -e called
fi
chmod 600 fixture-token
runWrapper 0
test -f called
rm called fixture-token
export OP_SERVICE_ACCOUNT_TOKEN=synthetic-override
runWrapper 0
test -f called
test ! -s stderr
unset OP_SERVICE_ACCOUNT_TOKEN
