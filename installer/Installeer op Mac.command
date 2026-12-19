#!/bin/bash
# Installeert ScanDrop voor deze gebruiker: de Mac verschijnt dan op het
# scherm van de HP-printer onder "Scannen naar computer".
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
LABEL="nl.farcon.scandrop"
APP="$HOME/Applications/ScanDrop.app"
EXE="$APP/Contents/MacOS/scandrop"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
DOMAIN="gui/$(id -u)"

case "$(uname -m)" in
  arm64) BIN="$HERE/bin/scandrop-macos-arm64" ;;
  *)     BIN="$HERE/bin/scandrop-macos-intel" ;;
esac
[ -f "$BIN" ] || { echo "Programmabestand niet gevonden: $BIN"; exit 1; }

echo "ScanDrop installeren..."

# Een eventueel draaiende versie eerst stoppen.
launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true

mkdir -p "$APP/Contents/MacOS"
cp "$BIN" "$EXE"
chmod 755 "$EXE"

cat > "$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>$LABEL</string>
  <key>CFBundleName</key><string>ScanDrop</string>
  <key>CFBundleDisplayName</key><string>ScanDrop</string>
  <key>CFBundleExecutable</key><string>scandrop</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>LSUIElement</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>ScanDrop haalt scans op bij de HP-printer op je netwerk.</string>
</dict>
</plist>
EOF

xattr -cr "$APP" 2>/dev/null || true
codesign --force --sign - --identifier "$LABEL" "$APP" >/dev/null 2>&1 || true

# Configuratie aanmaken bij de eerste installatie; daarna blijft die staan.
CONFIG="$HOME/Library/Application Support/ScanDrop/config.json"
if [ -f "$CONFIG" ]; then
  "$EXE" init
else
  PRINTER="${1:-${SCANDROP_PRINTER:-}}"
  if [ -n "$PRINTER" ]; then
    "$EXE" init "$PRINTER"
  elif ! "$EXE" init; then
    # Zelf zoeken leverde niets op: dan toch het adres vragen.
    read -r -p "IP-adres van de printer (te vinden op het printerscherm onder Netwerk): " PRINTER
    "$EXE" init "$PRINTER"
  fi
fi

mkdir -p "$HOME/Library/LaunchAgents"
cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$EXE</string>
    <string>start</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ProcessType</key><string>Interactive</string>
  <key>LimitLoadToSessionType</key><string>Aqua</string>
  <key>StandardErrorPath</key><string>$HOME/Library/Application Support/ScanDrop/stderr.log</string>
</dict>
</plist>
EOF

launchctl bootstrap "$DOMAIN" "$PLIST"
launchctl enable "$DOMAIN/$LABEL" 2>/dev/null || true

sleep 4
echo
echo "Laatste regels uit het logboek:"
tail -n 5 "$HOME/Library/Application Support/ScanDrop/scandrop.log" 2>/dev/null || true
echo
echo "Klaar. Kies op de printer: Scannen > Scannen naar computer > deze Mac."
echo "Instellingen: $HOME/Library/Application Support/ScanDrop/config.json"
