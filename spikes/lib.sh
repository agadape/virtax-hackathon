export VIRTAX_API="$IP" VIRTAX_API_KEY="$(cat ~/virtax/.virtax-state/api-key)"
export PATH="$HOME/.local/bin:$PATH"
disk() { local d; d=$(vx disk from-image "$1" --name "$2" --json | jq -r .id); timeout 300 vx disk wait "$d" >&2; echo "$d"; }
point() { local p; p=$(vx machine capture "$1" --name "$2" --json | jq -r .id); vx point wait "$p" >&2; echo "$p"; }
fork() { # point name
  local b k; b=$(vx point get "$1" --json | jq -r '.disks[] | select(.name=="boot") | .disk')
  k=$(vx disk copy "$b" --name "$2" --json | jq -r .id)
  vx machine create "$k" --point "$1" --name "$2" --net "eth0=$NET" --wait --json | jq -r .id; }
get() { vx machine exec "$1" -- wget -qO- "http://127.0.0.1:8080$2"; }
stop() { vx machine stop "$1" --force --wait >/dev/null; }
