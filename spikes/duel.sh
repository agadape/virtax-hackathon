# Stock vs one cgroup per machine vs a machine-aware sched_ext scheduler.
. spikes/lib.sh
lscpu -e | sed 's/^/DUEL /'
cat > /tmp/probe.py <<'PY'
import time
def lat(s):
    o=[]; e=time.monotonic()+s
    while time.monotonic()<e:
        t=time.monotonic(); time.sleep(0.001); o.append((time.monotonic()-t-0.001)*1e3)
    o.sort(); return o
def spin(s):
    n=0; e=time.monotonic()+s
    while time.monotonic()<e: n+=1
    return n/s/1e6
a=lat(6); print(f"wake ms p50={a[len(a)//2]:.2f} p99={a[int(len(a)*.99)]:.2f} max={a[-1]:.2f} spin={spin(6):.2f}")
PY
D=$(disk docker.io/library/python:3.12-alpine duel)
V=$(vx machine create "$D" --name victim --net "eth0=$NET" --wait --json -- sleep infinity | jq -r .id)
vpid=; for p in $(pgrep -x virtax-vmm); do sudo cat /proc/$p/task/*/comm | grep -q virtax-cpu && vpid=$p; done
probe() { echo "DUEL $1: $(vx machine exec "$V" -- python -c "$(cat /tmp/probe.py)")"; }
probe alone
for i in 1 2 3; do K=$(vx disk copy "$D" --name "noisy-$i" --json | jq -r .id); vx disk wait "$K" >&2
  vx machine create "$K" --name "noisy-$i" --cpus 4 --net "eth0=$NET" --wait --json -- sh -c 'for i in 1 2 3 4; do while :; do :; done & done; wait' >/dev/null; done
sleep 3; probe stock
pin() { for p in $(pgrep -x virtax-vmm); do [ "$p" = "$vpid" ] && sudo taskset -acp "$1" "$p" || sudo taskset -acp "$2" "$p"; done >/dev/null 2>&1; }
pin 0 1-3; probe "ceiling (one cpu to itself)"; probe "ceiling (one cpu to itself)"; pin 0-3 0-3
echo +cpu | sudo tee /sys/fs/cgroup/cgroup.subtree_control >/dev/null; sudo mkdir -p /sys/fs/cgroup/vxm; echo +cpu | sudo tee /sys/fs/cgroup/vxm/cgroup.subtree_control >/dev/null
for p in $(pgrep -x virtax-vmm); do sudo mkdir -p /sys/fs/cgroup/vxm/$p; echo $p | sudo tee /sys/fs/cgroup/vxm/$p/cgroup.procs >/dev/null; done
sudo bpftool btf dump file /sys/kernel/btf/vmlinux format c > /tmp/vmlinux.h
clang -O2 -g -target bpf -D__TARGET_ARCH_x86 -I/tmp -Wno-missing-declarations -c spikes/fair.bpf.c -o /tmp/fair.o || exit 1
for r in 1 2 3; do
  probe "cgroup"
  sudo mkdir -p /sys/fs/bpf/fair; sudo bpftool struct_ops register /tmp/fair.o /sys/fs/bpf/fair 2>&1 | tail -40 | sed 's/^/DUEL reg /'
  sleep 1; echo "DUEL state $(cat /sys/kernel/sched_ext/state)"; probe "sched_ext"; echo "DUEL state $(cat /sys/kernel/sched_ext/state)"
  sudo rm -rf /sys/fs/bpf/fair; sleep 1
done
sudo dmesg | grep -i sched_ext | tail -12 | sed 's/^/DUEL dmesg /'
