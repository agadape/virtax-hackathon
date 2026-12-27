# Does to a program in a container all that the agent does to one in a copy, for
# a while: the program must go on, its data must stay whole, and no value may
# come twice. No machine is needed for it.
# usage: soak.sh <image> <program> <how long> [VARIABLE=value]...
# With COPIES=1 the agent looks through their memory as with {"look": "copies"}.
# With FINDS=kind the agent must have found and repaired such a generator.
set -u
image=$1 program=$2 long=$3; shift 3
case $program in *.js) run='node -e "$SRC"' ;; *.py) run='python -c "$SRC"' ;; *.sh) run='sh -c "$SRC"' ;; esac
more=(); for v in "$@"; do more+=(-e "$v"); done
docker rm -f app >/dev/null 2>&1
for try in 1 2 3 4; do # the registry sometimes hangs up
  docker image inspect "$image" >/dev/null 2>&1 || docker pull -q "$image" && break
  sleep $((try * 5))
done
sudo sysctl -qw kernel.core_pattern=/tmp/core.%p
docker run -d --name app --ulimit core=-1 "${more[@]}" -e SRC="$(cat "test/$program")" "$image" \
  sh -c "$run 2>/tmp/errors; echo \"ended with \$?\" >>/tmp/errors; sleep 9999" >/dev/null || { echo "SOAK FAIL $image did not start"; exit 1; }
sleep ${WAIT:-8}
copies=; for v in "$@"; do [ "$v" = COPIES=1 ] && copies=-copies; done
sudo agent/soak.test -test.run Soak -test.v -soak "$long" $copies | tee /tmp/found; found=${PIPESTATUS[0]}
for v in "$@"; do case $v in FINDS=*) grep -q "repaired map\[[^]]*${v#*=}:" /tmp/found || { echo "SOAK found no ${v#*=}"; found=1; } ;; esac; done
sleep 1
errors=$(docker exec app cat /tmp/errors)
[ -n "$errors" ] && echo "SOAK the program: $errors"
if docker exec app sh -c 'ls /tmp/core.* && apk add -q gdb musl-dbg' 2>/dev/null; then # where it died
  docker exec app sh -c 'for c in /tmp/core.*; do gdb -batch -ex "x/6i \$pc-12" -ex "info registers" -ex "bt 30" $(which node || which python) $c 2>&1; done' |
    grep -vE '^\[New LWP|^warning|^$' | cut -c1-260 | sed 's/^/CORE /'
fi
docker exec app cat /tmp/ticks | awk '
  { kind = $1; sub(/^[^.]*\./, "", kind) }
  kind == "data" { if ($2 != "whole") broken++; next }
  kind == "begins" || kind == "made" { next }
  { n++; if (seen[kind " " $2]++) twice[kind]++ }
  END {
    printf "SOAK %d values, data broken %d times", n, broken
    for (k in twice) { printf ", %s twice %d", k, twice[k]; bad = 1 }
    print ""; exit bad || broken || !n
  }'; values=$?
[ $found = 0 ] && [ $values = 0 ] && [ -z "$errors" ] && echo "SOAK PASS $image $program $*" || { echo "SOAK FAIL $image $program $*"; exit 1; }
