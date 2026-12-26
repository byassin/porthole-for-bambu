# Porthole for Bambu

Your Bambu Lab X2D as liquid glass widgets on your desktop, for Windows, with a
Mac version to follow. They show the printer's camera without opening Bambu
Studio, and tell you how the print is going.

![Porthole showing a pretend printer](docs/live.png)

*The picture above is the pretend printer used for testing.*

## What it does

- Floats on the desktop as separate cards: the live camera, the print, temperatures and AMS spools
- Comes in small (camera only), medium (camera and print) and large (everything), as many widgets and printers as you like
- Resizes from any edge or corner, and a click on the picture hides its buttons
- Shows the camera at full speed, with zoom up to 8× and full screen
- Says whether the picture is live, frozen (and how old it is) or gone, and reconnects by itself
- Alerts you when a print finishes, fails or pauses, or the printer reports a problem
- Lives by the clock (Windows) or in the menu bar (Mac), and opens with Ctrl+Alt+P or ⌃⌥P
- Lets go of the camera when hidden, so another app can use it
- Remembers each widget's place and size, and your printers, and keeps each access code locked on your computer

It only listens. It can't start, pause or stop a print.

## Set up

1. On the printer, open **Settings > General** and turn on **LAN Only Liveview**.
   Leave **LAN Only Mode** off, so cloud printing and Bambu Handy keep working.
2. Download Porthole from [Releases](../../releases) and open it. It isn't signed, so:
   - **Windows** may say it doesn't know the app. Choose **More info**, then **Run anyway**.
   - **macOS** stops it the first time. Open **System Settings > Privacy & Security** and choose **Open Anyway**.
3. Type the access code from the printer's screen (**Settings > Network**).

Porthole needs Windows 10 or 11, or macOS 12 or later, on the same network as the printer.

## How it works

The X2D serves its camera as H.264 over RTSPS on port 322, and publishes its
status over MQTT on port 8883. Porthole reads both directly, with no cloud and
no server in between. The video is decoded by Windows (Media Foundation) or
macOS (VideoToolbox), so there is nothing else to install. The interface is
drawn with [Gio](https://gioui.org), and the glass is worked out pixel by pixel
in `liquid.go`. On Windows each widget is a window with nothing but what's drawn
in it (`stage_windows.go`).

The access code is locked with Windows' own encryption (DPAPI), or with a key
in the Mac's Keychain. The printer uses a certificate that Bambu Lab signs
itself, so Porthole accepts it without checking who signed it. Use it on a
network you trust.

Only the X2D has been tried. Other Bambu Lab printers that serve RTSPS on port
322 may work too.

## Build it

You need Go 1.26 or later.

```sh
packaging/windows.sh   # Porthole for Bambu.exe, from any system
packaging/mac.sh       # Porthole for Bambu.app, on a Mac with Xcode's command line tools
```

There is a pretend printer to try things on, with no printer needed:

```sh
cd pretend-printer
go run . -h264 scene.h264 -ip 127.0.0.1   # access code a1b2c3d4
```

## Thanks

To the [ha-bambulab](https://github.com/greghesp/ha-bambulab) project for
collecting the printer's error texts, and to the authors of everything in
[Licences.txt](packaging/Licences.txt).

## Licence

[MIT](LICENSE). This is an independent project. It isn't made, endorsed or
supported by Bambu Lab, whose names belong to them.
