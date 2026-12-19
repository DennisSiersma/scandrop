#!/bin/bash
# Bouwt alle programma's en de Windows-zip in dist/upload. De Mac-app wordt
# daarna op een Mac ondertekend en genotariseerd met scripts/release-mac.sh.
set -euo pipefail
cd "$(dirname "$0")"

VERSION="$(sed -n 's/^const version = "\(.*\)"/\1/p' main.go)"
UP="dist/upload"
WIN="dist/ScanDrop-$VERSION-Windows"
rm -rf dist
mkdir -p "$UP" "$WIN/bin" "$WIN/windows"

export CGO_ENABLED=0
build() { GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w $3" -o "$UP/$4" .; }
build darwin  arm64 ""               scandrop-darwin-arm64
build darwin  amd64 ""               scandrop-darwin-amd64
build windows amd64 "-H windowsgui"  scandrop-windows-amd64.exe
build windows arm64 "-H windowsgui"  scandrop-windows-arm64.exe
build linux   amd64 ""               scandrop-linux-amd64
build linux   arm64 ""               scandrop-linux-arm64

cp "$UP/scandrop-windows-amd64.exe" "$WIN/bin/scandrop.exe"
cp "$UP/scandrop-windows-arm64.exe" "$WIN/bin/scandrop-arm64.exe"
cp installer/*.cmd "$WIN/"
cp installer/windows/*.ps1 "$WIN/windows/"
cp README.md "$WIN/LEESMIJ.md"
cp LICENSE "$WIN/"
(cd dist && zip -qr "upload/ScanDrop-$VERSION-Windows.zip" "ScanDrop-$VERSION-Windows")
ls -1 "$UP"
