# No machine here, only what the agent does to stop a program: freezes and thaws
# it many times. Does the program live?
set -u
image=$1 minutes=$2
sudo sysctl -qw kernel.core_pattern=core
for n in 1 2 3 4; do
  docker run -d --name "app$n" --cpus 1 -e SRC="$(cat test/app.js)" "$image" sh -c 'node -e "$SRC" 2>/tmp/errors; echo "ended with $?" >>/tmp/errors; sleep 9999' >/dev/null
done
sleep 6
end=$(($(date +%s) + minutes * 60)) cycles=0 dead=0
while [ "$(date +%s)" -lt "$end" ] && [ "$dead" -lt 12 ]; do
  for n in 1 2 3 4; do
    group=/sys/fs/cgroup/system.slice/docker-$(docker inspect -f '{{.Id}}' "app$n").scope
    sudo bash -c "for i in {1..50}; do
      echo 1 > $group/cgroup.freeze; until grep -q 'frozen 1' $group/cgroup.events; do :; done; sleep 0.0\$((RANDOM % 90 + 10))
      echo 0 > $group/cgroup.freeze; sleep 0.0\$((RANDOM % 90 + 10)); done" &
  done
  wait; cycles=$((cycles + 200))
  for n in 1 2 3 4; do
    errors=$(docker exec "app$n" cat /tmp/errors)
    if [ -n "$errors" ]; then
      dead=$((dead + 1)); echo "RESULT [$image frozen only] died after $cycles cycles: $errors"
      docker rm -f "app$n" >/dev/null
      docker run -d --name "app$n" --cpus 1 -e SRC="$(cat test/app.js)" "$image" sh -c 'node -e "$SRC" 2>/tmp/errors; echo "ended with $?" >>/tmp/errors; sleep 9999' >/dev/null; sleep 5
    fi
  done
done
echo "RESULT [$image frozen only] TOTAL $cycles cycles, $dead dead"
