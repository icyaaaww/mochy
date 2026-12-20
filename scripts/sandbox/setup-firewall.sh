#!/usr/bin/env bash
# Configure Linux host firewall DROP rules for Mochy's managed Docker sandbox
# bridge (br-mochy-sb) across iptables/ip6tables and native nftables.
#
# Usage:
#   sudo scripts/sandbox/setup-firewall.sh [--iface br-mochy-sb] [--backend auto|iptables|nftables|both] [--blocked-cidrs "cidr1,cidr2"] [--remove]
#
# Every blocked destination uses DROP (never REJECT) so VerifyIsolation can
# distinguish active firewall enforcement (ETIMEDOUT) from an unfiltered port
# returning TCP RST (ECONNREFUSED).
set -euo pipefail

BRIDGE_IFACE="${MOCHY_BRIDGE_IFACE:-br-mochy-sb}"
BLOCKED_CIDRS="${MOCHY_BLOCKED_CIDRS:-}"
BACKEND="auto"
REMOVE=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --iface)
      BRIDGE_IFACE="$2"
      shift 2
      ;;
    --backend)
      BACKEND="$2"
      shift 2
      ;;
    --blocked-cidrs)
      BLOCKED_CIDRS="$2"
      shift 2
      ;;
    --remove)
      REMOVE=1
      shift
      ;;
    *)
      echo "setup-firewall: unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

PRIVATE_CIDRS=(
  "10.0.0.0/8"
  "172.16.0.0/12"
  "192.168.0.0/16"
  "100.64.0.0/10"
  "127.0.0.0/8"
  "169.254.0.0/16"
  "224.0.0.0/4"
  "240.0.0.0/4"
)

if [ -n "$BLOCKED_CIDRS" ]; then
  IFS=',' read -r -a EXTRA_CIDRS <<< "$BLOCKED_CIDRS"
  for cidr in "${EXTRA_CIDRS[@]}"; do
    trimmed="${cidr//[[:space:]]/}"
    [ -n "$trimmed" ] && PRIVATE_CIDRS+=("$trimmed")
  done
fi

remove_iptables() {
  if command -v iptables >/dev/null 2>&1; then
    iptables -D DOCKER-USER -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-FWD 2>/dev/null || true
    iptables -D INPUT -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-IN 2>/dev/null || true
    iptables -F MOCHY-SANDBOX-FWD 2>/dev/null || true
    iptables -X MOCHY-SANDBOX-FWD 2>/dev/null || true
    iptables -F MOCHY-SANDBOX-IN 2>/dev/null || true
    iptables -X MOCHY-SANDBOX-IN 2>/dev/null || true
  fi
  if command -v ip6tables >/dev/null 2>&1; then
    ip6tables -D DOCKER-USER -i "$BRIDGE_IFACE" -j DROP 2>/dev/null || true
    ip6tables -D INPUT -i "$BRIDGE_IFACE" -j DROP 2>/dev/null || true
  fi
}

apply_iptables() {
  if ! command -v iptables >/dev/null 2>&1; then
    echo "setup-firewall: iptables not found" >&2
    return 1
  fi

  iptables -N DOCKER-USER 2>/dev/null || true
  iptables -N MOCHY-SANDBOX-FWD 2>/dev/null || true
  iptables -N MOCHY-SANDBOX-IN 2>/dev/null || true
  iptables -F MOCHY-SANDBOX-FWD
  iptables -F MOCHY-SANDBOX-IN

  # Block all new host-bound traffic arriving from sandbox containers.
  iptables -A MOCHY-SANDBOX-IN -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  iptables -A MOCHY-SANDBOX-IN -j DROP

  # Block RFC1918, CGNAT, loopback, link-local/metadata, multicast, and extra CIDRs.
  iptables -A MOCHY-SANDBOX-FWD -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  for cidr in "${PRIVATE_CIDRS[@]}"; do
    iptables -A MOCHY-SANDBOX-FWD -d "$cidr" -j DROP
  done
  iptables -A MOCHY-SANDBOX-FWD -j RETURN

  iptables -C INPUT -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-IN 2>/dev/null || \
    iptables -I INPUT 1 -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-IN
  iptables -C DOCKER-USER -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-FWD 2>/dev/null || \
    iptables -I DOCKER-USER 1 -i "$BRIDGE_IFACE" -j MOCHY-SANDBOX-FWD

  if command -v ip6tables >/dev/null 2>&1; then
    ip6tables -N DOCKER-USER 2>/dev/null || true
    ip6tables -C INPUT -i "$BRIDGE_IFACE" -j DROP 2>/dev/null || \
      ip6tables -I INPUT 1 -i "$BRIDGE_IFACE" -j DROP
    ip6tables -C DOCKER-USER -i "$BRIDGE_IFACE" -j DROP 2>/dev/null || \
      ip6tables -I DOCKER-USER 1 -i "$BRIDGE_IFACE" -j DROP
  fi
}

remove_nftables() {
  if command -v nft >/dev/null 2>&1; then
    nft delete table inet mochy_sandbox 2>/dev/null || true
  fi
}

apply_nftables() {
  if ! command -v nft >/dev/null 2>&1; then
    echo "setup-firewall: nft not found" >&2
    return 1
  fi
  local cidr_list=""
  for cidr in "${PRIVATE_CIDRS[@]}"; do
    if [ -n "$cidr_list" ]; then
      cidr_list="${cidr_list}, ${cidr}"
    else
      cidr_list="${cidr}"
    fi
  done

  nft -f - <<EOF
table inet mochy_sandbox
delete table inet mochy_sandbox

table inet mochy_sandbox {
  set blocked_v4 {
    type ipv4_addr
    flags interval
    elements = { ${cidr_list} }
  }

  chain input {
    type filter hook input priority -10; policy accept;
    iifname "${BRIDGE_IFACE}" ct state established,related accept
    iifname "${BRIDGE_IFACE}" drop
  }

  chain forward {
    type filter hook forward priority -10; policy accept;
    iifname "${BRIDGE_IFACE}" ct state established,related accept
    iifname "${BRIDGE_IFACE}" meta nfproto ipv6 drop
    iifname "${BRIDGE_IFACE}" ip daddr @blocked_v4 drop
  }
}
EOF
}

if [ "$REMOVE" -eq 1 ]; then
  case "$BACKEND" in
    iptables) remove_iptables ;;
    nftables) remove_nftables ;;
    auto|both)
      remove_iptables
      remove_nftables
      ;;
    *)
      echo "setup-firewall: unknown backend: $BACKEND" >&2
      exit 2
      ;;
  esac
  exit 0
fi

case "$BACKEND" in
  iptables)
    apply_iptables
    ;;
  nftables)
    apply_nftables
    ;;
  both)
    apply_iptables
    apply_nftables
    ;;
  auto)
    applied=0
    if command -v iptables >/dev/null 2>&1; then
      apply_iptables
      applied=1
    fi
    if command -v nft >/dev/null 2>&1; then
      apply_nftables
      applied=1
    fi
    if [ "$applied" -eq 0 ]; then
      echo "setup-firewall: neither iptables nor nft found" >&2
      exit 1
    fi
    ;;
  *)
    echo "setup-firewall: unknown backend: $BACKEND" >&2
    exit 2
    ;;
esac
