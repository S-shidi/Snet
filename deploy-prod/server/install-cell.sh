#!/usr/bin/env bash
# One-command SNET Cell deployer (snetserv + relay + snet-edge).
#
# Minimal usage:
#   sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --email you@example.com
#
# Everything else is derived automatically: public IP, GHCR images (default
# registry), secrets, TLS via certbot, compose validation, pull and start.
# Key info is printed on success.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TEMPLATE="$ROOT/deploy-prod/server/compose.yaml"

NAME=""
DOMAIN=""
DIR=""
PUBLIC_IP=""
EMAIL=""
VERSION=""
SNET_PORT=8090
PROBE_PORT=8091
RELAY_PORT=8092
RELAY_METRICS_PORT=8094
INTERNAL_PORT=8096
INTERNAL_BIND_IP=127.0.0.1
INTERNAL_ALLOW_CIDR="172.16.0.0/12"
SNETSERV_IMAGE="${SNET_SNETSERV_IMAGE:-}"
RELAY_IMAGE="${SNET_RELAY_IMAGE:-}"
EDGE_IMAGE="${SNET_EDGE_IMAGE:-}"
REGISTRY_PREFIX="${SNET_REGISTRY:-ghcr.io/s-shidi}"
CERT=""
KEY=""
DB_SOURCE=""
SERVER_ID=""
START=1
FORCE=0
PULL=1
PUBLIC_CREATE_MODE=""
PUBLIC_CREATE_CODE=""

usage() {
  cat <<'EOF'
Usage: install-cell.sh --domain DOMAIN [options]

Required:
  --domain DOMAIN              Public domain, e.g. snet.example.com

Options:
  --name NAME                  Cell/project name (default: snet)
  --version VERSION            Image tag version (default: latest; pin e.g. v1.3.2)
  --email EMAIL                Let's Encrypt account email (auto-issued when cert missing)
  --image-snetserv IMAGE       Full snetserv image reference (default: <REGISTRY>/snet-snetserv:vVERSION)
  --image-relay IMAGE          Full relay image reference (default: <REGISTRY>/snet-relay:vVERSION)
  --image-edge IMAGE           Full snet-edge image reference (default: <REGISTRY>/snet-edge:vVERSION)
  --dir DIR                    Deployment dir (default: /opt/stacks/NAME)
  --public-ip IP               Expected public IPv4 (default: auto-detect)
  --snet-port PORT             HTTPS API port (default: 8090)
  --probe-port PORT            UDP probe port (default: 8091)
  --relay-port PORT            Relay v2 UDP port (default: 8092)
  --relay-metrics-port PORT    Relay metrics loopback port (default: 8094)
  --internal-port PORT         Internal admin RPC port (default: 8096)
  --internal-bind-ip IP        Internal RPC bind IP (default: 127.0.0.1)
  --internal-allow-cidr CIDR   Internal RPC allow CIDR (default: 172.16.0.0/12)
  --cert PATH                  TLS fullchain (default: /etc/letsencrypt/live/DOMAIN/fullchain.pem)
  --key PATH                   TLS private key (default: /etc/letsencrypt/live/DOMAIN/privkey.pem)
  --db-source PATH             Copy an existing bbolt DB into data/snet.db
  --server-id ID               Preserve a stable snetserv identity
  --public-create MODE         Network creation policy: open|code|disabled
  --create-code CODE           Verification code for code mode (default: generate)
  --pull                       Pull images before starting (default)
  --no-pull                    Do not pull images
  --no-start                   Prepare files only
  --force                      Replace existing compose/.env (backs up .env)
  -h, --help                   Show this help

Image default prefix (registry) can be overridden via SNET_REGISTRY.
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) NAME="${2:?missing value}"; shift 2 ;;
    --domain) DOMAIN="${2:?missing value}"; shift 2 ;;
    --version) VERSION="${2:?missing value}"; shift 2 ;;
    --email) EMAIL="${2:?missing value}"; shift 2 ;;
    --dir) DIR="${2:?missing value}"; shift 2 ;;
    --public-ip) PUBLIC_IP="${2:?missing value}"; shift 2 ;;
    --snet-port) SNET_PORT="${2:?missing value}"; shift 2 ;;
    --probe-port) PROBE_PORT="${2:?missing value}"; shift 2 ;;
    --relay-port) RELAY_PORT="${2:?missing value}"; shift 2 ;;
    --relay-metrics-port) RELAY_METRICS_PORT="${2:?missing value}"; shift 2 ;;
    --internal-port) INTERNAL_PORT="${2:?missing value}"; shift 2 ;;
    --internal-bind-ip) INTERNAL_BIND_IP="${2:?missing value}"; shift 2 ;;
    --internal-allow-cidr) INTERNAL_ALLOW_CIDR="${2:?missing value}"; shift 2 ;;
    --image-snetserv) SNETSERV_IMAGE="${2:?missing value}"; shift 2 ;;
    --image-relay) RELAY_IMAGE="${2:?missing value}"; shift 2 ;;
    --image-edge) EDGE_IMAGE="${2:?missing value}"; shift 2 ;;
    --cert) CERT="${2:?missing value}"; shift 2 ;;
    --key) KEY="${2:?missing value}"; shift 2 ;;
    --db-source) DB_SOURCE="${2:?missing value}"; shift 2 ;;
    --server-id) SERVER_ID="${2:?missing value}"; shift 2 ;;
    --public-create) PUBLIC_CREATE_MODE="${2:?missing value}"; shift 2 ;;
    --create-code) PUBLIC_CREATE_CODE="${2:?missing value}"; shift 2 ;;
    --pull) PULL=1; shift ;;
    --no-pull) PULL=0; shift ;;
    --no-start) START=0; shift ;;
    --force) FORCE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage; exit 2 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "run as root" >&2; exit 1; }
[[ -n "$DOMAIN" ]] || { echo "--domain is required" >&2; usage; exit 2; }

NAME="${NAME:-snet}"
VERSION="${VERSION:-${SNET_VERSION:-latest}}"
if [[ "$VERSION" != "latest" && "$VERSION" != v* ]]; then
  VERSION="v${VERSION}"
fi

DIR="${DIR:-/opt/stacks/$NAME}"
CERT="${CERT:-/etc/letsencrypt/live/$DOMAIN/fullchain.pem}"
KEY="${KEY:-/etc/letsencrypt/live/$DOMAIN/privkey.pem}"
PUBLIC_IP="${PUBLIC_IP:-$(curl -fsS4 --max-time 5 https://api.ipify.org 2>/dev/null || true)}"

command -v docker >/dev/null || { echo "docker is required" >&2; exit 1; }
docker compose version >/dev/null || { echo "docker compose v2 is required" >&2; exit 1; }
command -v openssl >/dev/null || { echo "openssl is required" >&2; exit 1; }

# Pre-flight checks (informational, never fatal on a hardened host).
if ! lsmod 2>/dev/null | grep -q '^wireguard' && ! modprobe wireguard 2>/dev/null; then
  echo "warning: kernel wireguard module is not loaded; embedded Hub will be degraded" >&2
fi

# Derive images from the registry prefix and version unless explicitly set.
SNETSERV_IMAGE="${SNETSERV_IMAGE:-${REGISTRY_PREFIX}/snet-snetserv:${VERSION}}"
RELAY_IMAGE="${RELAY_IMAGE:-${SNETSERV_IMAGE/\/snet-snetserv:/\/snet-relay:}}"
EDGE_IMAGE="${EDGE_IMAGE:-${SNETSERV_IMAGE/\/snet-snetserv:/\/snet-edge:}}"

install -d -m 700 "$DIR" "$DIR/data"

if [[ -f "$DIR/compose.yaml" && $FORCE -eq 0 ]]; then
  cmp -s "$TEMPLATE" "$DIR/compose.yaml" || {
    echo "$DIR/compose.yaml already exists and differs; rerun with --force" >&2
    exit 1
  }
else
  install -m 644 "$TEMPLATE" "$DIR/compose.yaml"
fi

if [[ -f "$DIR/.env" && $FORCE -eq 0 ]]; then
  echo "using existing $DIR/.env"
else
  if [[ -f "$DIR/.env" ]]; then
    cp -a "$DIR/.env" "$DIR/.env.bak.$(date +%Y%m%d%H%M%S)"
  fi
  SECRET="$(openssl rand -hex 32)"
  TOKEN="$(openssl rand -hex 32)"
  EDGE_TOKEN="$(openssl rand -hex 32)"

  # Public network creation policy. Default is "not open": use a verification
  # code. Flags skip the prompt; non-interactive installs also default to code.
  if [[ -z "$PUBLIC_CREATE_MODE" ]]; then
    if [[ -t 0 ]]; then
      read -r -p "是否开放网络创建（无需验证码）？[y/N] " _answer
      case "${_answer:-N}" in
        y|Y|yes|YES) PUBLIC_CREATE_MODE=open ;;
        *) PUBLIC_CREATE_MODE=code ;;
      esac
    else
      PUBLIC_CREATE_MODE=code
    fi
  fi
  case "$PUBLIC_CREATE_MODE" in
    open|code|disabled) ;;
    token) PUBLIC_CREATE_MODE=code ;;
    *) echo "invalid --public-create: $PUBLIC_CREATE_MODE (open|code|disabled)" >&2; exit 2 ;;
  esac
  if [[ "$PUBLIC_CREATE_MODE" == "code" && -z "$PUBLIC_CREATE_CODE" ]]; then
    if [[ -t 0 ]]; then
      read -r -p "创建验证码（留空自动生成）：" _code
      PUBLIC_CREATE_CODE="${_code:-$(openssl rand -hex 4 | tr '[:lower:]' '[:upper:]')}"
    else
      PUBLIC_CREATE_CODE="$(openssl rand -hex 4 | tr '[:lower:]' '[:upper:]')"
    fi
    CODE_PRINT="$PUBLIC_CREATE_CODE"
  fi
  umask 077
  cat > "$DIR/.env" <<EOF
SNET_CELL_NAME=$NAME
SNET_SNETSERV_IMAGE=$SNETSERV_IMAGE
SNET_RELAY_IMAGE=$RELAY_IMAGE
SNET_EDGE_IMAGE=$EDGE_IMAGE
SNETSERV_ID=$SERVER_ID

SNETSERV_PUBLIC_URL=https://$DOMAIN:$SNET_PORT
SNETSERV_PORT=$SNET_PORT
SNETSERV_PROBE_PORT=$PROBE_PORT
SNET_RELAY_PORT=$RELAY_PORT
SNET_RELAY_METRICS_PORT=$RELAY_METRICS_PORT
SNET_INTERNAL_PORT=$INTERNAL_PORT
SNET_INTERNAL_BIND_IP=$INTERNAL_BIND_IP
SNET_INTERNAL_ADMIN_ALLOW_CIDR=$INTERNAL_ALLOW_CIDR

SNET_RELAY_V2_ENDPOINTS=$DOMAIN:$RELAY_PORT
TLS_CERT_PATH=$CERT
TLS_KEY_PATH=$KEY

SNET_RELAY_SECRET=$SECRET
SNET_INTERNAL_ADMIN_TOKEN=$TOKEN
SNET_EDGE_TOKEN=$EDGE_TOKEN
SNET_RELAY_SECRET_OLD=

SNET_HUB_NODE_ID=
SNET_HUB_PUBLIC_KEY=
SNET_HUB_ENDPOINT=$DOMAIN:51821

# Public ingress (v1 single network). SNET_INGRESS_DISABLED=1 is the kill switch.
SNET_INGRESS_DISABLED=0
SNET_INGRESS_MULTI_NETWORK=0
SNET_INGRESS_MAX_ROUTES=500
SNET_INGRESS_MAX_ROUTES_PER_NETWORK=200
SNET_INGRESS_MAX_ROUTES_PER_DEVICE=32
SNET_INGRESS_RATE_PER_HOUR=120
SNET_INGRESS_BLOCKED_DOMAINS=

# Public network creation admission: open | code | disabled.
# Default is code: clients must enter the verification code below.
# After the first start, change it in the admin console; that value is
# authoritative and the .env value is only the initial seed.
SNET_PUBLIC_CREATE=$PUBLIC_CREATE_MODE
SNET_PUBLIC_CREATE_CODE=$PUBLIC_CREATE_CODE
SNET_CREATE_PER_HOUR=50
SNET_JOIN_PER_MINUTE=60
SNET_REGISTER_PER_MINUTE=30
SNET_MAX_NETWORKS=0
EOF
  chmod 600 "$DIR/.env"
fi

if [[ -n "$DB_SOURCE" ]]; then
  [[ -f "$DB_SOURCE" ]] || { echo "missing --db-source: $DB_SOURCE" >&2; exit 1; }
  if [[ -f "$DIR/data/snet.db" && $FORCE -eq 0 ]]; then
    echo "keeping existing $DIR/data/snet.db"
  else
    install -m 600 "$DB_SOURCE" "$DIR/data/snet.db"
  fi
fi

docker compose -p "$NAME" --env-file "$DIR/.env" -f "$DIR/compose.yaml" config >/dev/null

# Auto-issue TLS when the cert/key are missing (requires port 80 free; containers
# are not started yet, so standalone works on a fresh host).
if [[ $START -eq 1 && ( ! -f "$CERT" || ! -f "$KEY" ) ]]; then
  if ! command -v certbot >/dev/null 2>&1; then
    echo "certbot not found; installing certbot..." >&2
    if command -v apt-get >/dev/null 2>&1; then
      apt-get update -qq && apt-get install -y -qq certbot
    else
      echo "install certbot first, then rerun: sudo apt-get install -y certbot" >&2
      exit 1
    fi
  fi
  if ss -lntp '( sport = :80 )' 2>/dev/null | grep -q LISTEN; then
    echo "error: port 80 is in use; free it for certbot standalone, or set --cert/--key" >&2
    exit 1
  fi
  CERTBOT_ARGS=(certonly --standalone --non-interactive --agree-tos -d "$DOMAIN")
  if [[ -n "$EMAIL" ]]; then
    CERTBOT_ARGS+=(-m "$EMAIL")
  else
    echo "warning: no --email given; registering Let's Encrypt account without email" >&2
    CERTBOT_ARGS+=(--register-unsafely-without-email)
  fi
  certbot "${CERTBOT_ARGS[@]}"
fi

# Install a certbot renewal hook so the server container reloads new certs.
if [[ -f "$CERT" ]]; then
  HOOK="/etc/letsencrypt/renewal-hooks/deploy/snet-${NAME}-cell.sh"
  install -d -m 755 "$(dirname "$HOOK")"
  cat > "$HOOK" <<EOF
#!/bin/sh
case "\${RENEWED_LINEAGE:-}" in
  /etc/letsencrypt/live/$DOMAIN) docker restart ${NAME}-server >/dev/null ;;
esac
EOF
  chmod 755 "$HOOK"
fi

if [[ $START -eq 1 ]]; then
  [[ -f "$CERT" ]] || { echo "missing TLS cert: $CERT" >&2; exit 1; }
  [[ -f "$KEY" ]] || { echo "missing TLS key: $KEY" >&2; exit 1; }
  if [[ "$INTERNAL_BIND_IP" != "127.0.0.1" ]] && ! ip -o -4 addr show | awk '{print $4}' | grep -q "^${INTERNAL_BIND_IP}/"; then
    echo "warning: $INTERNAL_BIND_IP is not present on this host" >&2
  fi
  if [[ $PULL -eq 1 ]]; then
    docker compose -p "$NAME" --env-file "$DIR/.env" -f "$DIR/compose.yaml" pull
  fi
  docker compose -p "$NAME" --env-file "$DIR/.env" -f "$DIR/compose.yaml" up -d
fi

RESOLVED="$(getent ahostsv4 "$DOMAIN" 2>/dev/null | awk 'NR==1{print $1}' || true)"
if [[ -n "$PUBLIC_IP" && "$RESOLVED" != "$PUBLIC_IP" ]]; then
  echo "warning: $DOMAIN resolves to '${RESOLVED:-unresolved}', expected $PUBLIC_IP" >&2
fi

HEALTH_API="-"
if [[ $START -eq 1 ]]; then
  for _ in $(seq 1 30); do
    if curl -kfsS --max-time 2 "https://127.0.0.1:$SNET_PORT/healthz" >/dev/null 2>&1; then
      HEALTH_API="ok"
      break
    fi
    sleep 1
  done
  [[ "$HEALTH_API" == "ok" ]] || HEALTH_API="unreachable"
fi

cat <<EOF

SNET Cell deployed successfully.

  Cell:          $NAME
  Directory:     $DIR
  Version:       $VERSION
  Images:
    snetserv     $SNETSERV_IMAGE
    relay        $RELAY_IMAGE
    edge         $EDGE_IMAGE
  Public URL:    https://$DOMAIN:$SNET_PORT
  Relay v2:      $DOMAIN:$RELAY_PORT/udp
  Create policy: $(sed -n 's/^SNET_PUBLIC_CREATE=//p' "$DIR/.env" | tail -1)
  Create code:   ${CODE_PRINT:-see SNET_PUBLIC_CREATE_CODE in $DIR/.env}
  Internal RPC:  $INTERNAL_BIND_IP:$INTERNAL_PORT
  TLS cert:      $CERT
  DNS:           $DOMAIN -> ${PUBLIC_IP:-<public-ip>}
  Health:        API https://$DOMAIN:$SNET_PORT/healthz -> $HEALTH_API
  Renew hook:    /etc/letsencrypt/renewal-hooks/deploy/snet-${NAME}-cell.sh
  Status:        $([[ $START -eq 1 ]] && echo started || echo prepared-only)

Secrets were written to $DIR/.env (mode 0600) and are never printed.

Next:
  1. Register this Cell in the (private) admin-server if you operate one:
     internal URL http://$INTERNAL_BIND_IP:$INTERNAL_PORT,
     token env SNET_INTERNAL_ADMIN_TOKEN_<NAME>
  2. In the client, set the SnetServ address to https://$DOMAIN:$SNET_PORT
  3. Verify relay: curl -fsS http://127.0.0.1:$RELAY_METRICS_PORT/healthz
  4. Verify Hub:   docker exec ${NAME}-server sh -c 'wg show snet-hub0'
EOF
