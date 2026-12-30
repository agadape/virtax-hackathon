# Writes which keys an SSH server on this machine shows, whether one can log in with
# those in its files, and what a session sees that is open all the time.
mkdir -p /run/sshd /root/.ssh; chmod 700 /root/.ssh
tr -d - </proc/sys/kernel/random/uuid >/etc/machine-id
ssh-keygen -q -A
ssh-keygen -q -t ed25519 -N "" -f /root/.ssh/id_ed25519
cp /root/.ssh/id_ed25519.pub /root/.ssh/authorized_keys
sed -i 's/^root:[!*]*:/root:x:/' /etc/shadow # one that is locked cannot log in
# Else it shuts out whoever asks for its keys again and again and never logs in.
# Alpine has another by the name of sshd.pam.
$(command -v sshd.pam || command -v sshd) -De -o PerSourcePenalties=no 2>/tmp/sshd &
known() { rm -f $1; for f in /etc/ssh/ssh_host_*_key.pub; do echo "127.0.0.1 $(cut -d' ' -f1,2 $f)" >>$1; done; }
until ssh-keyscan -t ed25519 127.0.0.1 2>/dev/null | grep -q ssh; do sleep 0.2; done
known /tmp/first
# shellcheck disable=SC2016
ssh -o UserKnownHostsFile=/tmp/first -o StrictHostKeyChecking=yes root@127.0.0.1 'n=0; while :; do echo "session.begins $(date +%s)000 $n"; echo "session.machine-id $(cat /etc/machine-id) $n"; n=$((n + 1)); sleep 0.1; done' >>/tmp/ticks 2>/tmp/session &
n=0
while :; do
  echo "server.begins $(date +%s)000 $n"
  ssh-keyscan -T 3 127.0.0.1 2>/dev/null | grep -v "^#" | while read -r _ kind key; do echo "server.$kind $key $n"; done
  known /tmp/known
  # Only a server that has the keys that its files say lets this one in.
  ssh -o UserKnownHostsFile=/tmp/known -o StrictHostKeyChecking=yes -o ConnectTimeout=3 root@127.0.0.1 true 2>/tmp/login &&
    echo "server.login $(sort /tmp/known | sha256sum | cut -c1-32) $n"
  n=$((n + 1))
  sleep 0.1
done >>/tmp/ticks
