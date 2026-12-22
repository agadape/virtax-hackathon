# Repair the random state of an unmodified, running program after a fork. With and without.
. spikes/lib.sh
cat > /tmp/t.js <<'JS'
const c=require('crypto'),fs=require('fs');
setInterval(()=>fs.appendFileSync('/tmp/ticks',[c.randomBytes(8).toString('hex'),c.randomUUID(),Buffer.from(c.webcrypto.getRandomValues(new Uint8Array(8))).toString('hex'),Math.random()].join(' ')+'\n'),5);
JS
cat > /tmp/t.py <<'PY'
import random,ssl,time
f=open('/tmp/ticks','a')
while True:
    f.write(f"{ssl.RAND_bytes(8).hex()} {random.random()}\n"); f.flush(); time.sleep(0.005)
PY
cat > /tmp/cmp.py <<'PY'
import sys
what,names,at,*files=sys.argv[1:]; at=int(at)
runs=[[l.split() for l in open(f).read().splitlines()][at:] for f in files]
n=min(map(len,runs))
for c,name in enumerate(names.split(',')):
    v=[[r[c] for r in run[:n-1]] for run in runs]
    s=[set(x) for x in v]
    same=sum(1 for t in zip(*v) if len(set(t))<len(t)); shared=len((s[0]&s[1])|(s[0]&s[2])|(s[1]&s[2]))
    print(f"RESULT {what} {name}: {n-1} values per fork, {same} equal at the same place, {shared} seen in more than one fork")
PY
case_() { # runtime image names mode config command...
  local rt=$1 disk=$2 names=$3 mode=$4 cfg=$5; shift 5; local n="$rt-$mode" k m q t; local files=()
  k=$(vx disk copy "$disk" --name "$n" --json | jq -r .id); vx disk wait "$k" >&2
  m=$(vx machine create "$k" --name "$n" --net "eth0=$NET" --service mend --config "mend=$cfg" --wait --json -- "$@" | jq -r .id); sleep 5
  s=$(date +%s%N); q=$(vx machine capture "$m" --name "$n-pt" --json | jq -r .id); echo "LOG $n capture call $(( ($(date +%s%N)-s)/1000000 )) ms"
  vx point wait "$q" >&2; echo "LOG $n point ready after $(( ($(date +%s%N)-s)/1000000 )) ms"
  vx machine exec "$m" -- touch /tmp/captured; echo "LOG $n source let go after $(( ($(date +%s%N)-s)/1000000 )) ms"
  for i in 1 2 3; do t=$(fork "$q" "$n-$i"); sleep 2
    vx machine exec "$t" -- cat /tmp/ticks > "/tmp/$n-$i"; vx machine exec "$t" -- cat /tmp/mend.log > "/tmp/$n-$i.log"; sed "s/^/LOG $n fork $i: /" "/tmp/$n-$i.log"
    vx machine get "$t" --json | jq -c '{phase}' | sed "s/^/LOG $n fork $i /"; files+=("/tmp/$n-$i"); stop "$t"; done
  a=$(wc -l < <(vx machine exec "$m" -- cat /tmp/ticks)); sleep 1; echo "LOG $n source went from $a to $(vx machine exec "$m" -- cat /tmp/ticks | wc -l) ticks"; stop "$m"
  at=$(grep -h "after-start frozen" /tmp/$n-[123].log | sed 's/.*ticks=//' | sort -n | tail -1)
  python3 /tmp/cmp.py "$n" "$names" "$at" "${files[@]}"
}
N=$(disk docker.io/library/node:22-alpine node); P=$(disk docker.io/library/python:3.12-alpine py)
V=$(vx machine create "$(vx disk copy "$P" --name ver --json | jq -r .id)" --name ver --net "eth0=$NET" --wait --json -- sleep 999 | jq -r .id)
vx machine exec "$V" -- python -c 'import ssl,sys;print("LOG",sys.version,ssl.OPENSSL_VERSION)'; stop "$V"
for m in 'plain {"freeze":false,"mend":false}' 'mended {"freeze":true,"mend":true}'; do set -- $m
  case_ node "$N" randomBytes,randomUUID,getRandomValues,Math.random "$1" "$2" node -e "$(cat /tmp/t.js)"
  case_ python "$P" ssl.RAND_bytes,random.random "$1" "$2" python -c "$(cat /tmp/t.py)"
done
