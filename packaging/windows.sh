#!/bin/bash
# Builds "Porthole for Bambu.exe" and zips it. Works on Windows, Linux and macOS.
set -euo pipefail
cd "$(dirname "$0")/.."
rm -rf out && mkdir -p "out/Porthole for Bambu"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H=windowsgui -s -w" -o "out/Porthole for Bambu/Porthole for Bambu.exe" .
cp "packaging/Read me (Windows).txt" "out/Porthole for Bambu/Read me.txt"
cp packaging/Licences.txt "out/Porthole for Bambu/"
cd out
if command -v zip >/dev/null; then zip -qr Porthole-for-Bambu-Windows.zip "Porthole for Bambu"; else 7z a -bso0 Porthole-for-Bambu-Windows.zip "Porthole for Bambu"; fi
