# Which random sources repeat across forks of one warmed-up machine?
. spikes/lib.sh
cat > /tmp/r.js <<'JS'
const c=require('crypto'),fs=require('fs');
const f=()=>({mathRandom:Math.random(),randomUUID:c.randomUUID(),randomBytes:c.randomBytes(8).toString('hex'),webcrypto:Buffer.from(c.webcrypto.getRandomValues(new Uint8Array(8))).toString('hex'),boot_id:fs.readFileSync('/proc/sys/kernel/random/boot_id','utf8').trim()});
f();require('http').createServer((q,r)=>r.end(JSON.stringify(f()))).listen(8080);
JS
cat > /tmp/r.py <<'PY'
import http.server,random,ssl,secrets,json
def f(): return dict(random=random.random(),openssl_RAND_bytes=ssl.RAND_bytes(8).hex(),secrets=secrets.token_hex(8))
f()
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s): s.send_response(200); s.end_headers(); s.wfile.write(json.dumps(f()).encode())
    def log_message(s,*a): pass
http.server.HTTPServer(("",8080),H).serve_forever()
PY
N=$(disk docker.io/library/node:22-alpine node); P=$(disk docker.io/library/python:3.12-alpine pyr)
A=$(vx machine create "$N" --name node --net "eth0=$NET" --wait --json -- node -e "$(cat /tmp/r.js)" | jq -r .id)
B=$(vx machine create "$P" --name pyr --net "eth0=$NET" --wait --json -- python -c "$(cat /tmp/r.py)" | jq -r .id)
sleep 4; get "$A" / >/dev/null; get "$B" / >/dev/null
vx machine exec "$A" -- node -p 'process.version+" openssl "+process.versions.openssl'
for s in "node $A" "python $B"; do set -- $s; Q=$(point "$2" "$1-pt"); stop "$2"
  for i in 1 2 3; do T=$(fork "$Q" "$1-t$i"); echo "TWIN $1 $i $(get "$T" /)"; stop "$T"; done; done
