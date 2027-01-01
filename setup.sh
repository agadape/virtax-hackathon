#!/bin/bash
# Makes this computer a virtax cluster of one, with the agent of this repository
# in it. It is for an Ubuntu 26.04 or 24.04 with KVM, thrown away afterwards:
# it installs virtax, lets virtax's installer in over SSH, and opens forwarding.
# What a program needs to reach the cluster is then in ~/virtax/env.
set -euo pipefail
cd "$(dirname "$0")"
: "${VIRTAX_VERSION:=0.1.29}" # the release that all was tried on
export VIRTAX_VERSION
releases=https://storage.googleapis.com/virtax-releases
say() { printf '\n== %s\n' "$*"; }
again() { for wait in 5 15 45 0; do "$@" && return; [ $wait = 0 ] || sleep $wait; done; echo "gave up: $*" >&2; return 1; } # registries sometimes hang up

[ -f ~/virtax/env ] && { echo "~/virtax/env is there: this computer has its cluster already"; exit; }
fits() { "$@" >/dev/null 2>&1 || { echo "$why" >&2; exit 1; }; }
why="this has no apt-get: it is for Ubuntu 24.04 or 26.04" fits command -v apt-get
why="$(id -un) must be able to use sudo without a password: virtax's installer does" fits sudo -k -n true
sudo modprobe kvm_intel 2>/dev/null || sudo modprobe kvm_amd 2>/dev/null || true
why="this is no x86-64 computer, and the agent was never tried on another" fits [ "$(uname -m)" = x86_64 ]
why="there is no /dev/kvm: this computer cannot run virtual machines" fits [ -e /dev/kvm ]
kernel=$(uname -r)
why="this computer runs kernel $kernel, and virtax needs 6.17 or later: Ubuntu 26.04 has it, and 24.04 with linux-generic-hwe-24.04" fits [ "$(printf '%s\n' 6.17 "${kernel%%-*}" | sort -V | head -1)" = 6.17 ]
# virtax keeps 20 GB of the disk free. With less its storage only waits, and a
# machine that is made never starts and never says why.
room() { df --output=avail -BG /var/lib | tr -dc 0-9; }
if [ "${RUNNER_ENVIRONMENT:-}" = github-hosted ] && [ "$(room)" -lt 32 ]; then # a small one, thrown away after this
  for tools in /usr/local/lib/android /usr/share/{dotnet,swift,miniconda} /usr/local/.ghcup /opt/{ghc,microsoft,google} /opt/hostedtoolcache/{CodeQL,PyPy,go}; do sudo rm -rf "$tools" & done; wait
fi
why="only $(room) GB of the disk with /var/lib are free, and this needs 32: virtax leaves 20 of them free" fits [ "$(room)" -ge 32 ]
memory=$(awk '/^MemTotal/ { print int($2 / 1e6 + 0.5) }' /proc/meminfo)
why="this computer has $memory GB of memory, and needs 8 to run a machine and its copies" fits [ "$memory" -ge 8 ]
# The Node that is here, or that would be installed. It is not known before the first apt-get update.
node_fits() {
  local v; v=$(node -v 2>/dev/null || apt-cache policy nodejs | awk '/Candidate:/ { print $2 }'); v=${v#v}
  [[ $v != [0-9]* ]] || why="this computer has Node $v, or would get it from its packages, and this needs 22 or later" fits [ "${v%%.*}" -ge 22 ]
}
node_fits
if [ -z "${CI:-}" ]; then
  read -rp "This installs virtax $VIRTAX_VERSION on this computer and changes its network settings. Go on? [y/N] " answer || true
  [[ ${answer:-} == [yY]* ]] || { echo "Nothing was installed."; exit 1; }
fi

say "What is needed to build and to install"
need=(openssh-server jq curl)
command -v docker >/dev/null || need+=(docker.io)
command -v node >/dev/null && command -v npm >/dev/null || need+=(nodejs npm)
sudo apt-get update -qq
node_fits
[ -e "/lib/modules/$(uname -r)/build" ] || need+=("linux-headers-$(uname -r)") # virtax builds its module with them
sudo DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get install -y -qq "${need[@]}" >/dev/null
docker=docker; docker info >/dev/null 2>&1 || docker="sudo docker"
me=$(id -un)
read -r ip card < <(ip -j route get 1.1.1.1 | jq -r '.[0] | "\(.prefsrc) \(.dev)"')

say "A way in for virtax's installer"
answers() { [ -n "$(ss -Hltn 'sport = :22')" ]; } # to call it often would have it shut this computer out for a while
sudo systemctl start ssh 2>/dev/null || true
if ! answers; then
  # A machine of boxd has none inside. This one is for this computer alone, and gone at its next start.
  sudo install -d -m 755 /run/sshd
  sudo systemd-run -q --collect --unit=forkaudit-sshd /usr/sbin/sshd -D -o ListenAddress="$ip" -o AllowUsers="$me@$ip" -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no || true
  for wait in 1 1 2 3; do sleep $wait; ! answers || break; done
fi
answers || { echo "no SSH server answers at $ip, and virtax's installer comes in through one" >&2; exit 1; }
chmod go-w "$HOME"
install -d -m 700 ~/.ssh
[ -f ~/.ssh/id_ed25519 ] || ssh-keygen -q -t ed25519 -N "" -f ~/.ssh/id_ed25519
grep -qsFf ~/.ssh/id_ed25519.pub ~/.ssh/authorized_keys || cat ~/.ssh/id_ed25519.pub >>~/.ssh/authorized_keys
chmod 600 ~/.ssh/authorized_keys
ssh-keyscan -H "$ip" >>~/.ssh/known_hosts 2>/dev/null || true
ssh -o BatchMode=yes "$me@$ip" 'sudo -n true' || { echo "$me cannot sign in at $ip with the key in ~/.ssh, or not use sudo there" >&2; exit 1; }

say "The agent, and a registry for its image"
$docker rm -f forkaudit-registry >/dev/null 2>&1 || true
why="something else is at port 5000, where the registry for the agent's image would be" fits [ -z "$(ss -Hltn 'sport = :5000')" ]
$docker image inspect golang:1.25 >/dev/null 2>&1 || again $docker pull -q golang:1.25
$docker run --rm -v "$PWD/agent:/src" -w /src -e CGO_ENABLED=0 golang:1.25 go build -trimpath -ldflags=-s -buildvcs=false -o agent .
again $docker pull -q registry:2
# It asks nobody who they are, so nobody else may reach it. Only our own tests
# have machines of images that are in it, and need it at the address of the host.
at=(-p 127.0.0.1:5000:5000); [ -z "${CI:-}" ] || at+=(-p "$ip:5000:5000")
$docker run -d --restart unless-stopped --name forkaudit-registry "${at[@]}" registry:2 >/dev/null
$docker build -q -t localhost:5000/forkaudit:1 agent
again $docker push -q localhost:5000/forkaudit:1
(cd cli && again npm install --no-audit --no-fund --loglevel error)

say "The network"
sudo sysctl -qw net.ipv4.conf.all.rp_filter=2 net.ipv4.ip_forward=1
# The machines' addresses, which must not be this computer's own network.
block=10.64.0.0/10
if [[ $ip =~ ^10\.([0-9]+)\. ]] && ((BASH_REMATCH[1] >= 64 && BASH_REMATCH[1] < 128)); then block=10.128.0.0/10; fi
for rule in "-s $block" "-d $block -m conntrack --ctstate RELATED,ESTABLISHED"; do
  sudo iptables -C FORWARD $rule -j ACCEPT 2>/dev/null || sudo iptables -I FORWARD $rule -j ACCEPT
done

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
  # The installer takes the newest release unless it is told which. And without put_away
  # virtax promises only the memory there is, but copies share most of theirs.
  sed -i "s/^version = .*/version = \"$VIRTAX_VERSION\"/; s/^# overcommit = .*/overcommit = 2.0/" cluster.toml
  for line in "version = \"$VIRTAX_VERSION\"" "overcommit = 2.0"; do
    grep -qxF "$line" cluster.toml || { echo "virtax $VIRTAX_VERSION has another cluster.toml than this script knows: it lacks $line" >&2; exit 1; }
  done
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
