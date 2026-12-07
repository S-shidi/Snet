#!/bin/sh
set -eu

if [ "$(id -u)" -ne 0 ]; then
  echo "install-daemon.sh must run as root (use the app's administrator prompt)" >&2
  exit 1
fi

APP_BUNDLE="${1:?app bundle path required}"
USER_HOME="${2:-}"
SNETD_SRC="$APP_BUNDLE/Contents/Resources/snetd"
SNETD_DST="/usr/local/bin/snetd"
DATA_DIR="/usr/local/etc/snet"
PLIST="/Library/LaunchDaemons/com.snet.daemon.plist"
LABEL="com.snet.daemon"

if [ ! -x "$SNETD_SRC" ]; then
  echo "应用包损坏，缺少 snetd 核心" >&2
  exit 1
fi

install -d -m 0755 -o root -g wheel "$DATA_DIR"
install -m 0755 -o root -g wheel "$SNETD_SRC" "$SNETD_DST"

# Remove the old per-user config directory, which root cannot reliably use on
# newer macOS/SIP setups. Keep the device identity only in the new data dir.
if [ -n "$USER_HOME" ] && [ -d "$USER_HOME/Library/Application Support/virtual-net" ]; then
  rm -rf "$USER_HOME/Library/Application Support/virtual-net"
fi

cat > "$PLIST" <<PLIST_EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$SNETD_DST</string>
    <string>-config</string>
    <string>$DATA_DIR/config.json</string>
    <string>-device-id-file</string>
    <string>$DATA_DIR/device.id</string>
    <string>-ctl</string>
    <string>127.0.0.1:19432</string>
  </array>
  <key>StandardOutPath</key>
  <string>$DATA_DIR/snetd.log</string>
  <key>StandardErrorPath</key>
  <string>$DATA_DIR/snetd.log</string>
</dict>
</plist>
PLIST_EOF

chown root:wheel "$PLIST"
chmod 0644 "$PLIST"

launchctl bootout "system/$LABEL" 2>/dev/null || launchctl bootout system "$PLIST" 2>/dev/null || true
launchctl unload "$PLIST" 2>/dev/null || true
# Legacy vnet migration: an old com.vnet.daemon job may still own the ctl port.
launchctl bootout system/com.vnet.daemon 2>/dev/null || true
pkill -x vnetd 2>/dev/null || true
# Kill any snetd, including one left by an older Tauri/legacy install at a
# different path or label. A stale process would keep port 19432 and make the
# new daemon exit immediately (and, with an old KeepAlive plist, loop).
pkill -f "$SNETD_DST" 2>/dev/null || true
pkill -f "/usr/local/snet/bin/snetd" 2>/dev/null || true
pkill -x snetd 2>/dev/null || true
sleep 1
if ! launchctl load -w "$PLIST"; then
  launchctl bootstrap system "$PLIST"
  launchctl enable "system/$LABEL" 2>/dev/null || true
fi
launchctl kickstart -k "system/$LABEL" 2>/dev/null || true

# Verify the ctl endpoint with the new token, not just the TCP port: an old
# daemon can hold 19432 and reject this token. curl is present on macOS.
i=0
while [ "$i" -lt 50 ]; do
  if [ -f "$DATA_DIR/ctl-token" ] && \
     curl -fsS -m 2 -H "X-Ctl-Token: $(cat "$DATA_DIR/ctl-token")" \
       "http://127.0.0.1:19432/ctl/status" >/dev/null 2>&1; then
    echo "installed $LABEL (ctl ready)"
    exit 0
  fi
  i=$((i + 1))
  sleep 0.2
done

echo "installed $LABEL, but ctl is not ready; check $DATA_DIR/snetd.log" >&2
exit 1
