# An SSH server whose keys, machine-id and an open session are asked for again and
# again: see ssh.sh.
ARG base=debian:trixie-slim
FROM $base
RUN (apk add -q openssh openssh-server-pam || (apt-get update -qq && apt-get install -yqq openssh-server)) && rm -f /etc/ssh/ssh_host_* /etc/machine-id /var/lib/dbus/machine-id
COPY ssh.sh /
