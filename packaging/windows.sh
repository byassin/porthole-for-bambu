#!/bin/bash
# Builds "Bambu Porthole.exe" and zips it. Works on Windows, Linux and macOS.
set -euo pipefail
cd "$(dirname "$0")/.."
rm -rf out && mkdir -p "out/Bambu Porthole"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H=windowsgui -s -w" -o "out/Bambu Porthole/Bambu Porthole.exe" .
cp "packaging/Read me (Windows).txt" "out/Bambu Porthole/Read me.txt"
cp packaging/Licences.txt "out/Bambu Porthole/"
cd out
if command -v zip >/dev/null; then zip -qr Bambu-Porthole-Windows.zip "Bambu Porthole"; else 7z a -bso0 Bambu-Porthole-Windows.zip "Bambu Porthole"; fi
