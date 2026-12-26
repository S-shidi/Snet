#!/bin/sh
set -eu
umask 077

ENV_FILE=/etc/snet-acme/aliyun.env
if [ ! -r "$ENV_FILE" ]; then
  echo "missing credentials file: $ENV_FILE" >&2
  exit 1
fi

set -a
. "$ENV_FILE"
set +a
: "${Ali_Key:?Ali_Key is required}"
: "${Ali_Secret:?Ali_Secret is required}"
DEPLOY_ALI_CDN_DOMAIN="${DEPLOY_ALI_CDN_DOMAIN:-snet.ink www.snet.ink dl.snet.ink}"
export Ali_Key Ali_Secret DEPLOY_ALI_CDN_DOMAIN

ACME_HOME=/root/.acme.sh
ACME="$ACME_HOME/acme.sh"
MAIN_DOMAIN=snet.ink
CERT_DIR="$ACME_HOME/${MAIN_DOMAIN}_ecc"

if [ ! -f "$CERT_DIR/fullchain.cer" ]; then
  "$ACME" --issue \
    --home "$ACME_HOME" \
    --server letsencrypt \
    --keylength ec-384 \
    --dns dns_ali \
    -d "$MAIN_DOMAIN" \
    -d "*.${MAIN_DOMAIN}"
fi

if ! grep -q "Le_DeployHook='ali_cdn" "$CERT_DIR/${MAIN_DOMAIN}.conf" 2>/dev/null; then
  "$ACME" --deploy \
    --home "$ACME_HOME" \
    --ecc \
    -d "$MAIN_DOMAIN" \
    --deploy-hook ali_cdn
fi

"$ACME" --list --home "$ACME_HOME"
