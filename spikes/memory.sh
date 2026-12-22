# Can ordinary Linux tools see memory shared between forks?
. spikes/lib.sh
cat > /tmp/m.py <<'PY'
import http.server,os
b=bytearray(os.urandom(1<<20)*256)
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(s):
        if s.path=="/dirty":
            for i in range(0,128<<20,4096): b[i]^=1
        if s.path=="/read": sum(b[::4096])
        s.send_response(200); s.end_headers(); s.wfile.write(b"ok")
    def log_message(s,*a): pass
http.server.HTTPServer(("",8080),H).serve_forever()
PY
M=$(disk docker.io/library/python:3.12-alpine mem)
S=$(vx machine create "$M" --name mem --net "eth0=$NET" --wait --json -- python -c "$(cat /tmp/m.py)" | jq -r .id); sleep 6
show() { echo "MEM == $1 | host used MiB $(free -m | awk '/Mem/{print $2-$7}')"
  for p in $(pgrep -x virtax-vmm); do sudo ls "/proc/$p/task" | while read -r t; do sudo cat "/proc/$p/task/$t/comm"; done 2>/dev/null | grep -q virtax-cpu || continue
    echo "MEM pid $p $(sudo awk '/^(Rss|Pss|Shared_Clean|Shared_Dirty|Private_Clean|Private_Dirty):/{printf "%s%d ",$1,$2/1024}' "/proc/$p/smaps_rollup")"; done; }
show "source only"; Q=$(point "$S" mem-pt)
sudo perf stat -a -e kvm:kvm_page_fault,exceptions:page_fault_user -o /tmp/ps -- sleep 25 & sleep 1
F=(); for i in 1 2 3; do F+=("$(fork "$Q" "mem-$i")"); done; show "3 idle forks"
for f in "${F[@]}"; do get "$f" /read >/dev/null; done; show "each fork read 256 MiB"
get "${F[0]}" /dirty >/dev/null; show "fork 1 wrote 128 MiB"
wait; sed 's/^/MEM perf /' /tmp/ps | grep -E "fault"
echo "MEM symbols: $(sudo grep -cE '\[virtax_host\]' /proc/kallsyms), $(sudo grep -E 'virtax_memory_fault' /proc/kallsyms | head -2)"
sudo perf probe -a virtax_memory_fault -m virtax_host 2>&1 | sed 's/^/MEM probe /' | head -4
stop "$S"; for f in "${F[@]}"; do stop "$f"; done
