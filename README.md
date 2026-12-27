<p align="center"><img src="docs/icon.png" width="120" alt=""></p>
<h1 align="center">Porthole for Bambu</h1>
<p align="center">Your Bambu Lab printer's camera and print, floating on your desktop.<br>For Windows and Mac. Free and open source.</p>
<p align="center"><a href="../../releases/latest"><b>Download</b></a> · <a href="#set-up">Set up</a> · <a href="#if-something-doesnt-work">Help</a></p>

![The camera with the print, temperatures and AMS beside it](docs/porthole.jpg)

Porthole shows your printer's live camera without opening Bambu Studio, and tells
you how the print is going. It talks straight to the printer on your own network:
no cloud, no account, no server to run.

It was made for the **X2D**. The Windows version is used with a real one. The Mac
version is new, and has only been tested with a pretend printer so far. Other Bambu
Lab printers haven't been tried.

*The pictures on this page show the pretend printer that Porthole is tested with.*

## What it does

- **Live camera** at full speed, with zoom up to 8× and full screen
- **Print progress**: percent, layer, time left and when it will be done
- **Temperatures and AMS**: both nozzles, bed, chamber, and what's on each spool
- **Alerts** when a print finishes, fails or pauses, or the printer reports a problem
- **Always tells you where you stand**: live, frozen (and how old the picture is) or offline, and it reconnects by itself
- **Lives by the clock** (Windows) or **in the menu bar** (Mac), and opens with one shortcut
- **Lets go of the camera** when you hide it, so another app can use it
- **More than one printer**, with as many widgets as you like

It only listens. It can't start, pause or stop a print.

### Three sizes

Small is the camera alone. Medium adds the print. Large adds temperatures and AMS
filament. Drag any edge or corner to make a widget as big as you want.

![Small, medium and large](docs/sizes.jpg)

### Settings open beside the camera

You see what each one changes while you change it.

![The settings](docs/settings.jpg)

### The same on a Mac

![Porthole on a Mac](docs/mac.png)

## Set up

**1. On the printer,** open **Settings > General** and turn on **LAN Only Liveview**.
Leave **LAN Only Mode** off, so cloud printing and Bambu Handy keep working.

**2. On your computer,** get the newest zip from [Releases](../../releases/latest), unzip it and open Porthole for Bambu.

| | Needs | The first time |
| --- | --- | --- |
| **Windows** | Windows 10 or 11 | Windows may say it doesn't know the app. Choose **More info**, then **Run anyway**. |
| **Mac** | macOS 12 or later, Intel or Apple silicon | macOS stops it, because it isn't signed with an Apple developer account. Open **System Settings > Privacy & Security**, scroll down and choose **Open Anyway**. If it asks, let Porthole find devices on your local network: that's the printer. |

**3. Type the access code** from the printer's screen (**Settings > Network**) and press **Watch**.

The computer and the printer need to be on the same network.

## Using it

| | |
| --- | --- |
| Drag the picture or a card | Move the widget |
| Drag an edge or a corner | Make it bigger or smaller |
| Click the picture | Hide its buttons, or bring them back |
| Scroll, or <kbd>+</kbd> <kbd>-</kbd> <kbd>0</kbd> | Zoom in, out, and back |
| Double-click, or <kbd>F</kbd> | Full screen. <kbd>Esc</kbd> leaves it |
| <kbd>I</kbd> | Small, medium or large |
| <kbd>N</kbd> | Add a widget |
| <kbd>T</kbd> | Keep on top |
| <kbd>Ctrl</kbd>+<kbd>Alt</kbd>+<kbd>P</kbd>, or <kbd>⌃</kbd><kbd>⌥</kbd><kbd>P</kbd> on a Mac | Show or hide your widgets from anywhere |

Closing a widget only puts it away. To quit, use the icon by the clock or in the menu bar.

## If something doesn't work

<img src="docs/offline.jpg" width="300" align="right" alt="The help that shows when the printer is offline">

Porthole says what's wrong and what to check.

- **The printer isn't answering:** check that it's on, and on the same network as your computer. Guest networks often keep devices apart.
- **The camera is switched off:** turn on **LAN Only Liveview** on the printer.
- **The camera is busy:** the printer may show its camera to only one app at a time. Close the other one.
- **The code doesn't work:** read it again on the printer's screen. It changes when you refresh it there.
- **It worked before an update of the printer:** check that LAN Only Liveview is still on.

If you open an issue, `porthole.log` helps. It's in `%APPDATA%\Porthole` on Windows
and `~/Library/Application Support/Porthole` on a Mac. It never holds your access
code, but it can show your printer's address on your own network.

<br clear="right">

## Your access code and privacy

Porthole sends nothing to anyone. The access code stays on your computer, locked
with Windows' own encryption, or with a key in your Mac's Keychain. The cards'
glass is made from a blurred copy of your wallpaper, on your computer.

The printer uses a certificate that Bambu Lab signs itself, so Porthole accepts it
without checking who signed it. Use it on a network you trust.

## How it works

The X2D serves its camera as H.264 over RTSPS on port 322, and publishes its
status over MQTT on port 8883. Porthole reads both directly. Windows (Media
Foundation) or macOS (VideoToolbox) decodes the video, so there is nothing else to
install. The interface is drawn with [Gio](https://gioui.org), and the glass is
worked out pixel by pixel in `liquid.go`.

Other Bambu Lab printers that serve RTSPS on port 322 may work too. If you try one,
an issue saying how it went is welcome.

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
