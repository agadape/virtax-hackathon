#!/bin/bash
# Makes this computer a virtax cluster of one, with the agent of this repository
# in it. It is for an Ubuntu 26.04 with KVM that can be thrown away afterwards:
# it installs virtax, lets virtax's installer in over SSH, and opens forwarding.
# What a program needs to reach the cluster is then in ~/virtax/env.
set -euo pipefail
cd "$(dirname "$0")"
: "${VIRTAX_VERSION:=0.1.23}" # the release that all was tried on
export VIRTAX_VERSION
releases=https://storage.googleapis.com/virtax-releases
say() { printf '\n== %s\n' "$*"; }
again() { for wait in 5 15 45 0; do "$@" && return; [ $wait = 0 ] || sleep $wait; done; echo "gave up: $*" >&2; return 1; } # registries sometimes hang up

[ -f ~/virtax/env ] && { echo "~/virtax/env is there: this computer has its cluster already"; exit; }
sudo modprobe kvm_intel 2>/dev/null || sudo modprobe kvm_amd 2>/dev/null || true
fits() { "$@" || { echo "$why" >&2; exit 1; }; }
why="this is no x86-64 computer, and the agent was never tried on another" fits [ "$(uname -m)" = x86_64 ]
why="there is no /dev/kvm: this computer cannot run virtual machines" fits [ -e /dev/kvm ]
# virtax keeps 20 GB of the disk free. With less its storage only waits, and a
# machine that is made never starts and never says why.
room() { df --output=avail -BG /var/lib | tr -dc 0-9; }
if [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ] && [ "$(room)" -lt 32 ]; then # a small one, thrown away after this
  for tools in /usr/local/lib/android /usr/share/{dotnet,swift,miniconda} /usr/local/.ghcup /opt/{ghc,microsoft,google} /opt/hostedtoolcache/{CodeQL,PyPy,go}; do sudo rm -rf "$tools" & done; wait
fi
why="only $(room) GB of the disk with /var/lib are free, and this needs 32: virtax leaves 20 of them free" fits [ "$(room)" -ge 32 ]
memory=$(awk '/^MemTotal/ { print int($2 / 1e6 + 0.5) }' /proc/meminfo)
why="this computer has $memory GB of memory, and needs 8 to run a machine and its copies" fits [ "$memory" -ge 8 ]
if [ -z "${CI:-}" ]; then
  read -rp "This installs virtax $VIRTAX_VERSION on this computer and changes its network settings. Go on? [y/N] " answer || true
  [[ ${answer:-} == [yY]* ]] || exit 1
fi

say "What is needed to build and to install"
need=(openssh-server jq curl)
command -v docker >/dev/null || need+=(docker.io)
command -v node >/dev/null && command -v npm >/dev/null || need+=(nodejs npm)
sudo apt-get update -qq
[ -e "/lib/modules/$(uname -r)/build" ] || need+=("linux-headers-$(uname -r)") # virtax builds its module with them
sudo DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get install -y -qq "${need[@]}" >/dev/null
docker=docker; docker info >/dev/null 2>&1 || docker="sudo docker"
me=$(id -un)
read -r ip card < <(ip -j route get 1.1.1.1 | jq -r '.[0] | "\(.prefsrc) \(.dev)"')

say "The agent, and a registry for its image"
$docker image inspect golang:1.25 >/dev/null 2>&1 || again $docker pull -q golang:1.25
$docker run --rm -v "$PWD/agent:/src" -w /src -e CGO_ENABLED=0 golang:1.25 go build -trimpath -ldflags=-s -buildvcs=false -o agent .
again $docker pull -q registry:2
# It asks nobody who they are, so nobody else may reach it. Only our own tests
# have machines of images that are in it, and need it at the address of the host.
at=(-p 127.0.0.1:5000:5000); [ -z "${CI:-}" ] || at+=(-p "$ip:5000:5000")
$docker rm -f forkaudit-registry >/dev/null 2>&1 || true
$docker run -d --restart unless-stopped --name forkaudit-registry "${at[@]}" registry:2 >/dev/null
$docker build -q -t localhost:5000/forkaudit:1 agent
again $docker push -q localhost:5000/forkaudit:1
(cd cli && again npm install --no-audit --no-fund --loglevel error)

say "A way in for virtax's installer"
# Some machines have their own way to start one, or none.
sudo systemctl start ssh 2>/dev/null || ssh-keyscan "$ip" 2>/dev/null | grep -q . || { echo "no SSH server answers at $ip, and virtax's installer comes in through one"; exit 1; }
chmod go-w "$HOME"
install -d -m 700 ~/.ssh
[ -f ~/.ssh/id_ed25519 ] || ssh-keygen -q -t ed25519 -N "" -f ~/.ssh/id_ed25519
grep -qsFf ~/.ssh/id_ed25519.pub ~/.ssh/authorized_keys || cat ~/.ssh/id_ed25519.pub >>~/.ssh/authorized_keys
chmod 600 ~/.ssh/authorized_keys
ssh-keyscan -H "$ip" >>~/.ssh/known_hosts 2>/dev/null
ssh -o BatchMode=yes "$me@$ip" 'sudo -n true' || { echo "$me must be able to use sudo without a password"; exit 1; }
sudo sysctl -qw net.ipv4.conf.all.rp_filter=2 net.ipv4.ip_forward=1
# The machines' addresses, which must not be this computer's own network.
block=10.64.0.0/10
if [[ $ip =~ ^10\.([0-9]+)\. ]] && ((BASH_REMATCH[1] >= 64 && BASH_REMATCH[1] < 128)); then block=10.128.0.0/10; fi
sudo iptables -I FORWARD -s $block -j ACCEPT
sudo iptables -I FORWARD -d $block -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT

say "virtax $VIRTAX_VERSION"
mkdir -p ~/virtax
(
  cd ~/virtax
  file=virtax-install-linux-x86_64
  curl -fsSLO --retry 5 "$releases/releases/$VIRTAX_VERSION/$file"
  curl -fsSL --retry 5 "$releases/releases/$VIRTAX_VERSION/SHA256SUMS" | grep " $file\$" | sha256sum -c
  install -m 755 $file virtax-install
  [ -f cluster.toml ] || ./virtax-install init --example single-node
  sed -i "s/ubuntu@192\.0\.2\.10/$me@$ip/; s/192\.0\.2\.10/$ip/g; s/^outside = .*/outside = \"$card\"/; s|^# addresses = \"10\.64\.0\.0/10\"|addresses = \"$block\"|" cluster.toml
  grep -q '^name = "forkaudit"' cluster.toml || cat >>cluster.toml <<'TOML'

[[cluster.guest_services]]
name = "forkaudit"
image = "localhost:5000/forkaudit:1"
command = ["/agent"]
hooks = ["before-capture", "after-start-from-point", "after-wake"]
TOML
  ./virtax-install up cluster.toml
)
curl -fsSL --retry 5 $releases/install-vx.sh | sh >/dev/null

export VIRTAX_API=$ip VIRTAX_API_KEY="$(cat ~/virtax/.virtax-state/api-key)" PATH="$HOME/.local/bin:$PATH"
net=$(vx network create --name forkaudit --json | jq -r .id)
# For our tests: machines may start from an image at a private address only when
# the cluster can sign in there, and this registry takes any name.
[ -z "${CI:-}" ] || echo unused | vx registry-credential create "$ip:5000" --username unused --password-stdin >/dev/null
(umask 077; cat >~/virtax/env <<ENV
export VIRTAX_API=$ip VIRTAX_API_KEY='$VIRTAX_API_KEY' NET=$net IP=$ip PATH="$HOME/.local/bin:\$PATH"
ENV
)
say "The cluster is ready:  . ~/virtax/env"
