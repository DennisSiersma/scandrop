#!/bin/bash
# Maakt een concept-release van GitHub Actions af. Draai dit op een Mac met
# het Developer ID-certificaat, het notarisatieprofiel "scandrop" en de
# sleutel voor updates:
#   scripts/release-mac.sh 1.4.0
# Het script bouwt een universal ScanDrop.app, ondertekent en notariseert
# die, ondertekent manifest.json voor de automatische updates en
# publiceert de release.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${1:?gebruik: scripts/release-mac.sh <versie>, bijvoorbeeld 1.4.0}"
TAG="v$VERSION"
REPO="DennisSiersma/scandrop"
KEY="${SCANDROP_UPDATE_KEY:-$HOME/.config/scandrop-release/update-signing-key.pem}"
PROFILE="${SCANDROP_NOTARY_PROFILE:-scandrop}"
OPENSSL="/opt/homebrew/bin/openssl"; [ -x "$OPENSSL" ] || OPENSSL="$(command -v openssl)"

IDENTITY="$(security find-identity -v -p codesigning | sed -n 's/.*"\(Developer ID Application: .*\)"/\1/p' | head -1)"
[ -n "$IDENTITY" ] || { echo "Geen Developer ID Application-certificaat gevonden (Xcode > Instellingen > Accounts > Beheer certificaten)."; exit 1; }
[ -f "$KEY" ] || { echo "Sleutel voor updates ontbreekt: $KEY"; exit 1; }
grep -q "const version = \"$VERSION\"" main.go || { echo "main.go staat niet op versie $VERSION."; exit 1; }
PUB="$("$OPENSSL" pkey -in "$KEY" -pubout -outform DER | tail -c 32 | base64)"
grep -q "const updatePublicKey = \"$PUB\"" updater.go || { echo "De sleutel past niet bij updatePublicKey in updater.go."; exit 1; }

W="$(mktemp -d)"
trap 'rm -rf "$W"' EXIT

echo "Wachten op de concept-release van GitHub Actions..."
for _ in $(seq 1 90); do
  gh release view "$TAG" -R "$REPO" >/dev/null 2>&1 && break
  sleep 10
done
gh release download "$TAG" -R "$REPO" -D "$W/in"

echo "Universal app bouwen..."
APP="$W/ScanDrop.app"
mkdir -p "$APP/Contents/MacOS"
lipo -create -output "$APP/Contents/MacOS/scandrop" "$W/in/scandrop-darwin-arm64" "$W/in/scandrop-darwin-amd64"
chmod 755 "$APP/Contents/MacOS/scandrop"
sed "s/__VERSION__/$VERSION/g" macos/Info.plist > "$APP/Contents/Info.plist"
[ "$("$APP/Contents/MacOS/scandrop" versie)" = "ScanDrop $VERSION" ] || { echo "Het programma meldt een andere versie."; exit 1; }

echo "Ondertekenen met $IDENTITY..."
codesign --force --options runtime --timestamp --sign "$IDENTITY" --identifier nl.farcon.scandrop "$APP"
codesign --verify --deep --strict --verbose=2 "$APP"

echo "Notariseren bij Apple (meestal een paar minuten)..."
ditto -c -k --keepParent "$APP" "$W/notarize.zip"
xcrun notarytool submit "$W/notarize.zip" --keychain-profile "$PROFILE" --wait
xcrun stapler staple "$APP"
spctl --assess --type execute --verbose "$APP"

mkdir -p "$W/out"
MACZIP="ScanDrop-$VERSION-Mac.zip"
ditto -c -k --keepParent "$APP" "$W/out/$MACZIP"

echo "Manifest voor de updates maken en ondertekenen..."
sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
cat > "$W/out/manifest.json" <<JSON
{
  "version": "$VERSION",
  "files": {
    "mac": {"name": "$MACZIP", "sha256": "$(sha "$W/out/$MACZIP")"},
    "windows-amd64": {"name": "scandrop-windows-amd64.exe", "sha256": "$(sha "$W/in/scandrop-windows-amd64.exe")"},
    "windows-arm64": {"name": "scandrop-windows-arm64.exe", "sha256": "$(sha "$W/in/scandrop-windows-arm64.exe")"},
    "linux-amd64": {"name": "scandrop-linux-amd64", "sha256": "$(sha "$W/in/scandrop-linux-amd64")"},
    "linux-arm64": {"name": "scandrop-linux-arm64", "sha256": "$(sha "$W/in/scandrop-linux-arm64")"}
  }
}
JSON
"$OPENSSL" pkeyutl -sign -inkey "$KEY" -rawin -in "$W/out/manifest.json" -out "$W/manifest.sig.bin"
base64 < "$W/manifest.sig.bin" > "$W/out/manifest.json.sig"
"$OPENSSL" pkey -in "$KEY" -pubout -out "$W/pub.pem"
"$OPENSSL" pkeyutl -verify -pubin -inkey "$W/pub.pem" -rawin -in "$W/out/manifest.json" -sigfile "$W/manifest.sig.bin"

echo "Uploaden en publiceren..."
gh release upload "$TAG" -R "$REPO" --clobber "$W/out/$MACZIP" "$W/out/manifest.json" "$W/out/manifest.json.sig"
gh release delete-asset "$TAG" scandrop-darwin-arm64 -R "$REPO" -y
gh release delete-asset "$TAG" scandrop-darwin-amd64 -R "$REPO" -y
gh release edit "$TAG" -R "$REPO" --draft=false --latest
echo "Klaar: https://github.com/$REPO/releases/tag/$TAG"
