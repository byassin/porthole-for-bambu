<p align="center"><img src="docs/icon.png" width="120" alt=""></p>
<h1 align="center">Porthole for Bambu</h1>
<p align="center">Your Bambu Lab printer's camera and print, floating on your desktop.<br>For Windows and Mac. Free and open source.</p>
<p align="center"><a href="../../releases/latest"><b>Download</b></a> · <a href="#set-up">Set up</a> · <a href="#if-something-doesnt-work">Help</a></p>

![The camera with the print, temperatures and AMS beside it](docs/porthole.jpg)

Porthole shows your printer's live camera without opening Bambu Studio, and tells
you how the print is going. It talks straight to the printer on your own network:
no cloud, no account, no server to run.

It's made for every Bambu Lab printer with a camera, from the A1 mini to the H2 series.
See [which printers](#which-printers) for what has been tried so far.

*The pictures on this page show the pretend printer that Porthole is tested with. Its
camera view is a 3D scene, modelled on what a real one shows.*

## What it does

- **Live camera**, as fast as the printer sends it, with zoom up to 8× and full screen
- **Print progress**: percent, layer, time left and when it will be done
- **Temperatures and AMS**: nozzles, bed, chamber, and what's on each spool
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

**1. On the printer,** switch the camera on for your own network.

| | Where |
| --- | --- |
| **X1, X2, P2 and H2 series** | **Settings > General > LAN Only Liveview**. Leave **LAN Only Mode** off, so cloud printing and Bambu Handy keep working. |
| **A1 series** | **Settings > Camera Options > Video** |
| **P1 series** | Nothing to switch on |

**2. On your computer,** get Porthole from [Releases](../../releases/latest).

| | Download | The first time |
| --- | --- | --- |
| **Windows** 10 or 11 | `Porthole-for-Bambu-Setup.exe`. Open it and choose **Install**. | Windows may say it doesn't know the app. Choose **More info**, then **Run anyway**. |
| **macOS** 12 or later, Intel or Apple silicon | `Porthole-for-Bambu.dmg`. Open it and drag Porthole to Applications. | macOS stops it, because it isn't signed with an Apple developer account. Open **System Settings > Privacy & Security**, scroll down and choose **Open Anyway**. If it asks, let Porthole find devices on your local network: that's the printer. |

**3. Type the access code** from the printer's screen (with its network or LAN settings) and press **Watch**.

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

To update, install the new version over the old one. To remove it, use **Installed
apps** on Windows, or drag it to the Trash on a Mac.

## Which printers

| | Camera | Tried on a real one |
| --- | --- | --- |
| **X2D** | Video | Yes, on Windows |
| **X1, P2 and H2 series** | Video, the same way as the X2D | Not yet |
| **P1 and A series** | A photo or two a second. That's all these printers send. | Not yet |

The ones marked "not yet" follow how those printers are known to work, and were
tested with a pretend printer. The Mac version has only met the pretend printer
too. If you try one, [an issue](../../issues) saying how it went is very welcome.

## If something doesn't work

<img src="docs/offline.jpg" width="300" align="right" alt="The help that shows when the printer is offline">

Porthole says what's wrong and what to check.

- **The printer isn't answering:** check that it's on, and on the same network as your computer. Guest networks often keep devices apart.
- **The camera is switched off:** turn on **LAN Only Liveview** on the printer. On an A1 it's **Video**, in the camera options.
- **The camera is busy:** the printer may show its camera to only one app at a time. Close the other one.
- **The code doesn't work:** read it again on the printer's screen. It changes when you refresh it there.
- **Porthole asks if it's your printer:** its certificate changed. Say yes if you just updated, reset or moved it. Otherwise look at the address on the printer's screen first.
- **It worked before an update of the printer:** check that LAN Only Liveview is still on.

If you open an issue, `porthole.log` helps. It's in `%APPDATA%\Porthole` on Windows
and `~/Library/Application Support/Porthole` on a Mac. It never holds your access
code, but it can show your printer's address on your own network.

<br clear="right">

## Your access code and privacy

Porthole sends nothing to anyone. The access code stays on your computer, locked
with Windows' own encryption, or with a key in your Mac's Keychain. The cards'
glass is made from a blurred copy of your wallpaper, on your computer.

The code only goes to the printer you added. Bambu Lab signs its printers'
certificates itself, so a computer can't check them like a website's. Porthole notes
the printer's key when you add it, the way SSH does, and won't send your code to
anything that can't prove it has that key, even at the same address with the same
serial number. If the certificate changes, which can happen after you update or reset
the printer, Porthole asks you first. That first time is the one it can't check, so
add your printer on a network you trust.

It reads the camera and the status report, and has no way to start, stop or change a
print. The code for all this is in `trust.go`, if you want to check.

## How it works

The X, H and P2 series serve their camera as H.264 over RTSPS on port 322. The P1
and A series send JPEG photos over TLS on port 6000. All of them publish their
status over MQTT on port 8883. Porthole reads these directly. Windows (Media
Foundation) or macOS (VideoToolbox) decodes the video, so there is nothing else to
install. The interface is drawn with [Gio](https://gioui.org), and the glass is
worked out pixel by pixel in `liquid.go`.

## Build it

You need Go 1.26 or later.

```sh
packaging/windows.sh   # the Windows installer, from any system
packaging/mac.sh       # the Mac disk image, on a Mac with Xcode's command line tools
```

There is a pretend printer to try things on, with no printer needed:

```sh
cd pretend-printer
go run . -h264 scene.h264 -ip 127.0.0.1        # access code a1b2c3d4
go run . -photos 'photos/*.jpg' -ip 127.0.0.1  # the same, as a P1S
```

## Licence

[MIT](LICENSE). The parts it's built from are in [Licences.txt](packaging/Licences.txt).
This is an independent project. It isn't made, endorsed or
supported by Bambu Lab, whose names belong to them.
