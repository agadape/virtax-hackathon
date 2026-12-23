# Does to a program in a container all that the agent does to one in a copy, for
# a while: the program must go on, its data must stay whole, and no value may
# come twice. No machine is needed for it.
# usage: soak.sh <image> <program> <how long> [VARIABLE=value]...
set -u
image=$1 program=$2 long=$3; shift 3
case $program in *.js) run='node -e "$SRC"' ;; *.py) run='python -c "$SRC"' ;; esac
more=(); for v in "$@"; do more+=(-e "$v"); done
docker rm -f app >/dev/null 2>&1
docker run -d --name app "${more[@]}" -e SRC="$(cat "test/$program")" "$image" \
  sh -c "$run 2>/tmp/errors; echo \"ended with \$?\" >>/tmp/errors; sleep 9999" >/dev/null
sleep 8
sudo agent/soak.test -test.run Soak -test.v -soak "$long"; found=$?
sleep 1
errors=$(docker exec app cat /tmp/errors)
[ -n "$errors" ] && echo "SOAK the program: $errors"
docker exec app cat /tmp/ticks | awk '
  { kind = $1; sub(/^[^.]*\./, "", kind) }
  kind == "data" { if ($2 != "whole") broken++; next }
  kind == "begins" { next }
  { n++; if (seen[kind " " $2]++) twice[kind]++ }
  END {
    printf "SOAK %d values, data broken %d times", n, broken
    for (k in twice) { printf ", %s twice %d", k, twice[k]; bad = 1 }
    print ""; exit bad || broken || !n
  }'; values=$?
[ $found = 0 ] && [ $values = 0 ] && [ -z "$errors" ] && echo "SOAK PASS $image $program $*" || { echo "SOAK FAIL $image $program $*"; exit 1; }
