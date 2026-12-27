#!/bin/bash
# Runs the finished app against the pretend printer, uses it, and takes pictures of it.
set -uo pipefail
cd "$(dirname "$0")/.."
cc -framework ApplicationServices -o out/hand packaging/hand.c
(cd pretend-printer && go build -o ../out/printer .)
echo '{}' > out/ctl
sudo out/printer -h264 pretend-printer/scene.h264 -ip 127.0.0.1 -ctl out/ctl > out/printer.log 2>&1 &
sleep 2
export PORTHOLE_HOST=127.0.0.1 PORTHOLE_CODE=a1b2c3d4 PORTHOLE_PNG=out/frame.png
go test -run 'TestWatch' -v . 2>&1 | tee out/test.log
grep -q '^ok' out/test.log || failed=1
data="$HOME/Library/Application Support/Porthole"
set="$data/settings.json"
mkdir -p "$data"
echo '{"widgets":[{"printer":"","size":1,"place":[60,40],"width":400}]}' > "$set"
at() { python3 -c "import json,sys; s=json.load(open(sys.argv[1])); print([(w.get('place'),w.get('width'),w.get('size')) for w in s['widgets']])" "$set"; }
shot() { screencapture -x "out/$1.png"; }
hdiutil attach out/Porthole-for-Bambu.dmg | tail -1; open "/Volumes/Porthole for Bambu"; sleep 4; shot dmg
osascript -e 'tell application "Finder" to close every window'
cp -R "/Volumes/Porthole for Bambu/Porthole for Bambu.app" /Applications/
hdiutil detach "/Volumes/Porthole for Bambu"
app="/Applications/Porthole for Bambu.app"
codesign --verify --deep --strict --verbose=2 "$app" 2>&1 | tee out/sign.log; [ "${PIPESTATUS[0]}" = 0 ] || { echo "signature not valid"; failed=1; }
hand() { out/hand "$@"; sleep 1; }
{ hand screen "${SCREEN:-1024}"; system_profiler SPDisplaysDataType | tail -12; } 2>&1 | tee out/screen.log
open "$app"; sleep 6; shot 01
read -r width height < <(osascript -l JavaScript -e 'ObjC.import("AppKit"); const f = $.NSScreen.mainScreen.frame.size; f.width + " " + f.height')
echo "screen $width $height" >> out/screen.log
hand click $((width / 2 + 60)) $(((height - 232) / 5 + 202)); sleep 4; shot 00 # let it find devices
hand click 290 436; shot 02                  # type its address instead
hand type 127.0.0.1; hand key 48             # Tab
printf a1b2c3d4 | pbcopy; hand key 9 0x100000; shot 03 # paste the code
hand key 36; sleep 5; shot 1                 # Return
{
hand move 300 250; shot 2                    # the buttons appear
hand click 300 250; echo "quiet: $(grep -c hide_buttons "$set")"; hand click 300 250
hand scroll 300 250 3; shot 3                # zoomed
hand key 29                                  # 0: back to 1x
hand key 34; hand key 34; shot 4; at         # i: large, small
hand key 34; at
hand drag 300 150 200 60; at; shot 5         # carried
front() { echo "$1: $(osascript -e 'tell application "System Events" to name of first process whose frontmost is true')"; }
hand click 620 394; sleep 1; shot 11; hand move 400 700; hand key 53     # settings
hand drag 686 426 120 90; sleep 1; at; shot 12        # a corner, pulled
hand drag 291 250 60 0; sleep 1; at; shot 13          # the left edge, pushed
hand key 34; sleep 1; shot 14; hand key 34; hand key 34 # large
hand double 500 300; sleep 1; shot 6         # full screen
hand key 53; sleep 1                         # Esc
hand right 500 300; shot 7; hand key 53      # the menu
echo '{"gcode_state":"FINISH","mc_percent":100,"mc_remaining_time":0}' > out/ctl; sleep 3; shot 8; sleep 3; shot 16
hand key 35 0xC0000; sleep 1; shot 9         # ⌃⌥P puts it away
hand key 35 0xC0000; sleep 2; shot 10        # and back
front before; hand click 272 250; front "after a click on the shadow"; hand click 700 700
osascript -e 'tell application "Porthole for Bambu" to quit'; sleep 2; cp "$data/porthole.log" out/first.log; pgrep -f 'MacOS/Porthole' && echo "didn't quit"
open "$app"; sleep 7; shot 15; at           # the code, the place and the size are remembered
} 2>&1 | tee out/use.log
osascript -e 'tell application "Porthole for Bambu" to quit' || true
sleep 2
pgrep -f "MacOS/Porthole" && { echo "still open"; failed=1; }
cp "$HOME/Library/Application Support/Porthole/porthole.log" out/
ls ~/Library/Logs/DiagnosticReports | grep -i porthole && cat ~/Library/Logs/DiagnosticReports/Porthole* > out/crash.log
exit ${failed:-0}
