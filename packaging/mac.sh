#!/bin/bash
# Builds "Porthole for Bambu.app" for Intel and Apple silicon, and zips it.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0
rm -rf out && mkdir -p out
for a in arm64:arm64 amd64:x86_64; do
	GOOS=darwin GOARCH=${a%:*} CC="clang -arch ${a#*:}" go build -trimpath -ldflags "-s -w" -o "out/${a%:*}" . &
	pids+=($!)
done
for p in "${pids[@]}"; do wait "$p"; done
app="out/Porthole for Bambu/Porthole for Bambu.app/Contents"
mkdir -p "$app/MacOS" "$app/Resources" out/icon.iconset
lipo -create -output "$app/MacOS/Porthole" out/arm64 out/amd64
cp packaging/Info.plist "$app/"
for s in 16 32 128 256 512; do
	sips -z $s $s packaging/icon.png --out out/icon.iconset/icon_${s}x${s}.png >/dev/null
	sips -z $((s * 2)) $((s * 2)) packaging/icon.png --out out/icon.iconset/icon_${s}x${s}@2x.png >/dev/null
done
iconutil -c icns -o "$app/Resources/icon.icns" out/icon.iconset
codesign --force --sign - "out/Porthole for Bambu/Porthole for Bambu.app"
cp "packaging/Read me (Mac).txt" "out/Porthole for Bambu/Read me.txt"
cp packaging/Licences.txt "out/Porthole for Bambu/"
ditto -c -k --keepParent "out/Porthole for Bambu" "out/Porthole-for-Bambu-Mac.zip"
