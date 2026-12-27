#!/bin/bash
# What setup.sh refuses, on a computer that lacks what it needs, and that it can
# be run again after each. It breaks the computer on purpose: for a runner only.
set -uo pipefail
cd "$(dirname "$0")/.."
[ -n "${GITHUB_ACTIONS:-}" ] || { echo "only for a runner that is thrown away"; exit 1; }
bad=0
# refuses <name> <what it must say> <command...>: it must say so, end with 1, soon, and leave no virtax
refuses() {
  local name=$1 says=$2 start=$SECONDS out code; shift 2
  out=$("$@" 2>&1 </dev/null); code=$?
  if [ $code = 1 ] && grep -qF -- "$says" <<<"$out" && [ ! -e ~/virtax ]; then
    echo "ok    $name ($((SECONDS - start)) s): $(grep -F -- "$says" <<<"$out" | head -1)"
  else
    echo "WRONG $name: ended with $code, and said:"; tail -15 <<<"$out"; bad=1
  fi
}
as() { local who=$1; shift; (cd /opt/try && sudo -u "$who" env HOME="/home/$who" CI=1 "$@"); }
own=(env -u CI -u RUNNER_ENVIRONMENT) # as on a computer of somebody's own

if [ "$(uname -m)" != x86_64 ]; then
  refuses "another processor" "no x86-64 computer" ./setup.sh
  exit $bad
fi
if [ "$(. /etc/os-release; echo "$VERSION_ID")" = 22.04 ]; then
  refuses "a kernel too old for virtax" "virtax needs 6.17 or later" ./setup.sh
  exit $bad
fi

# First, for it makes room on the disk of a runner before it comes to Node.
mkdir -p /tmp/old; printf '#!/bin/sh\necho v18.19.1\n' >/tmp/old/node; chmod +x /tmp/old/node
refuses "an old Node" "has Node 18.19.1" env PATH="/tmp/old:$PATH" ./setup.sh

refuses "nobody answers" "Nothing was installed." "${own[@]}" ./setup.sh
refuses "no is answered" "Nothing was installed." bash -c 'echo n | env -u CI ./setup.sh'

sudo mv /usr/bin/apt-get /usr/bin/apt-get.away
refuses "no apt-get" "this has no apt-get" ./setup.sh
sudo mv /usr/bin/apt-get.away /usr/bin/apt-get

sudo cp -r . /opt/try; sudo chmod -R a+rX /opt/try
sudo useradd -m nosudo; sudo useradd -m -G sudo password; echo password:x | sudo chpasswd
refuses "a user without sudo" "nosudo must be able to use sudo" as nosudo ./setup.sh
refuses "sudo with a password" "password must be able to use sudo" as password ./setup.sh

sudo modprobe -a kvm_intel kvm_amd 2>/dev/null; sudo mv /dev/kvm /dev/kvm.away
refuses "no KVM" "there is no /dev/kvm" ./setup.sh
sudo mv /dev/kvm.away /dev/kvm

free=$(df --output=avail -BG /var/lib | tr -dc 0-9)
sudo fallocate -l $((free - 25))G /var/lib/full
refuses "a full disk" "GB of the disk with /var/lib are free, and this needs 32" "${own[@]}" ./setup.sh
sudo rm /var/lib/full

awk '/^MemTotal/ { $2 = 4000000 } 1' /proc/meminfo >/tmp/meminfo
refuses "4 GB of memory" "has 4 GB of memory, and needs 8" sudo unshare -m bash -c "mount --bind /tmp/meminfo /proc/meminfo && sudo -u $(id -un) env HOME=$HOME CI=1 ./setup.sh"

sudo systemctl mask --now ssh.socket ssh.service 2>/dev/null
sudo mv /usr/sbin/sshd /usr/sbin/sshd.away
refuses "no SSH server" "no SSH server answers" ./setup.sh
sudo mv /usr/sbin/sshd.away /usr/sbin/sshd

python3 -m http.server 5000 --bind 127.0.0.1 >/dev/null 2>&1 & taken=$!
sleep 1
refuses "port 5000 is taken" "something else is at port 5000" ./setup.sh
kill $taken; wait $taken 2>/dev/null

# After all of these it must still do its work, a second time as well. SSH stays
# off, as on a machine of boxd.
works() {
  local name=$1 says=$2 start=$SECONDS out code; shift 2
  out=$("$@" 2>&1 </dev/null); code=$?
  if [ $code = 0 ] && grep -qF -- "$says" <<<"$out"; then echo "ok    $name ($((SECONDS - start)) s)"
  else echo "WRONG $name: ended with $code, and said:"; tail -40 <<<"$out"; bad=1; fi
}
works "it installs after all that" "The cluster is ready" ./setup.sh
works "it is there already" "has its cluster already" ./setup.sh
rm -f ~/virtax/env # as when it was interrupted near its end
works "it goes on after an interruption" "The cluster is ready" ./setup.sh
echo "rules for forwarding: $(sudo iptables -S FORWARD | grep -cE '10\.(64|128)\.0\.0/10')"
exit $bad
