#!/bin/bash
# Builds the Windows download. It is Porthole itself: with "Setup" in its name it
# installs, and under any other name it just runs. Works on Windows, Linux and macOS.
set -euo pipefail
cd "$(dirname "$0")/.."
rm -rf out && mkdir -p out
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H=windowsgui -s -w" -o out/Porthole-for-Bambu-Setup.exe .
