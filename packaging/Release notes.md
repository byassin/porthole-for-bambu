A security update. Please install it over 3.4.0: your printers and widgets stay.

Thanks to ParadoxIsCoding, who [reviewed the code](https://github.com/byassin/porthole-for-bambu/issues/1) and found these:

- **Your access code only goes to your printer now.** Before, another device on your network could pretend to be a printer that was switched off and receive its code. Porthole now remembers the printer's key, and asks you if something else turns up in its place.
- **Broken data can't close Porthole any more.** Odd status reports, camera messages and picture sizes are turned away.
- **The build is easier to check.** Everything it uses is pinned to an exact version, and each download comes with a signed record of the code it was built from: `gh attestation verify Porthole-for-Bambu-Setup.exe -R byassin/porthole-for-bambu`.

If you used 3.4.0 on a network you don't trust, make a new access code on the printer's screen.

**To install:**

- **Windows 10 or 11:** open `Porthole-for-Bambu-Setup.exe` and choose **Update** or **Install**. If Windows says it doesn't know the app, choose **More info**, then **Run anyway**.
- **macOS 12 or later, Intel or Apple silicon:** open `Porthole-for-Bambu.dmg` and drag Porthole to Applications. macOS stops it the first time, because it isn't signed with an Apple developer account: open **System Settings > Privacy & Security** and choose **Open Anyway**.

It's used on Windows with a real X2D. The other printers, and the Mac version, have been tested with a pretend printer only, so please open an issue if something is off.
