#!/bin/sh
# Runs as root, then execs the server as appuser (uid 1000).
set -e

# A mounted docker.sock is the Docker sandbox's daemon: appuser joins the
# socket's group, whatever its gid. Some hosts (Docker Desktop, OrbStack)
# hand the socket to group 0; joining it gives nothing the socket itself
# does not, since the socket already commands the host's daemon.
if [ -S /var/run/docker.sock ]; then
  SOCK_GID=$(stat -c '%g' /var/run/docker.sock)
  if ! getent group "$SOCK_GID" >/dev/null 2>&1; then
    addgroup -g "$SOCK_GID" dockerhost
  fi
  # A restarted container keeps its groups: already a member is fine.
  addgroup appuser "$(getent group "$SOCK_GID" | cut -d: -f1)" 2>/dev/null || true
fi

# The data volume may have been created by Docker as root before this image
# supplied its owner. The state dir holds the install id; the recordings'
# default root is under it too.
mkdir -p /app/data/state
chown appuser:appuser /app/data /app/data/state
chmod 700 /app/data/state

# The log directory is a host bind mount, created by Docker as root when the
# host had none, or by the operator: the server needs to own it to create
# and rotate its file. Only the directory itself, nothing above it.
chown appuser:appuser /app/logs

exec su-exec appuser "$@"
