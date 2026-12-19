#!/bin/bash
# Bouwt de programma's voor macOS en Windows en pakt ze samen met de
# installers in als dist/ScanDrop-<versie>.zip.
set -euo pipefail
cd "$(dirname "$0")"

VERSION="$(sed -n 's/^const version = "\(.*\)"/\1/p' main.go)"
OUT="dist/ScanDrop-$VERSION"
rm -rf "$OUT" "$OUT.zip"
mkdir -p "$OUT/bin" "$OUT/windows"

export CGO_ENABLED=0
FLAGS=(-trimpath -ldflags "-s -w")
WINFLAGS=(-trimpath -ldflags "-s -w -H windowsgui")
GOOS=darwin  GOARCH=arm64 go build "${FLAGS[@]}"    -o "$OUT/bin/scandrop-macos-arm64" .
GOOS=darwin  GOARCH=amd64 go build "${FLAGS[@]}"    -o "$OUT/bin/scandrop-macos-intel" .
GOOS=windows GOARCH=amd64 go build "${WINFLAGS[@]}" -o "$OUT/bin/scandrop.exe" .
GOOS=windows GOARCH=arm64 go build "${WINFLAGS[@]}" -o "$OUT/bin/scandrop-arm64.exe" .
GOOS=linux   GOARCH=amd64 go build "${FLAGS[@]}"    -o "$OUT/bin/scandrop-linux-amd64" .
GOOS=linux   GOARCH=arm64 go build "${FLAGS[@]}"    -o "$OUT/bin/scandrop-linux-arm64" .

cp installer/*.command installer/*.cmd "$OUT/"
cp installer/windows/*.ps1 "$OUT/windows/"
cp README.md "$OUT/LEESMIJ.md"
cp LICENSE "$OUT/"
chmod +x "$OUT"/*.command "$OUT"/bin/scandrop-macos-* "$OUT"/bin/scandrop-linux-*

(cd dist && zip -qr "ScanDrop-$VERSION.zip" "ScanDrop-$VERSION")
echo "dist/ScanDrop-$VERSION.zip"
