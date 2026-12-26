#!/bin/bash
# Runs the finished app against the pretend printer and takes pictures of it.
set -uo pipefail
cd "$(dirname "$0")/.."
(cd pretend-printer && go build -o ../out/printer .)
echo '{}' > out/ctl
sudo out/printer -h264 pretend-printer/scene.h264 -ip 127.0.0.1 -ctl out/ctl > out/printer.log 2>&1 &
sleep 2
export PORTHOLE_HOST=127.0.0.1 PORTHOLE_CODE=a1b2c3d4 PORTHOLE_PNG=out/frame.png
go test -run 'TestWatch|TestSeed' -v . 2>&1 | tee out/test.log
grep -q '^ok' out/test.log || failed=1
open "out/Porthole for Bambu/Porthole for Bambu.app"
sleep 10
screencapture -x out/1.png
echo '{"gcode_state":"FINISH","mc_percent":100,"mc_remaining_time":0}' > out/ctl
sleep 5
screencapture -x out/2.png
pid=$(pgrep -f 'MacOS/Porthole')
osascript -e 'tell application "Porthole for Bambu" to quit' || true
sleep 2
pgrep -f 'MacOS/Porthole' && failed=1
cp "$HOME/Library/Application Support/Porthole/porthole.log" out/
ls ~/Library/Logs/DiagnosticReports | grep -i porthole && cat ~/Library/Logs/DiagnosticReports/Porthole* > out/crash.log
exit ${failed:-0}
