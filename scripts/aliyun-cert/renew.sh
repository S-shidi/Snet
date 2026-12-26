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

exec /root/.acme.sh/acme.sh --cron --home /root/.acme.sh
