//go:build windows

package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The download is Porthole itself under another name. Opened with "Setup" in
// its name, it copies itself to the place where Windows keeps one person's
// apps. That needs no administrator.

const (
	exeName      = appName + ".exe"
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\PortholeForBambu`
	homePage     = "https://github.com/byassin/porthole-for-bambu"
)

//go:embed packaging/Licences.txt
var licences []byte

var (
	procWindowThread = user32.NewProc("GetWindowThreadProcessId")
	clsidShellLink   = guid("00021401-0000-0000-C000-000000000046")
	iidShellLink     = guid("000214F9-0000-0000-C000-000000000046")
	iidPersistFile   = guid("0000010B-0000-0000-C000-000000000046")
)

func folder(id *windows.KNOWNFOLDERID) string {
	p, err := windows.KnownFolderPath(id, windows.KF_FLAG_CREATE)
	if err != nil {
		log.Print("folder: ", err)
	}
	return p
}

func homeDir() string {
	return filepath.Join(folder(windows.FOLDERID_LocalAppData), "Programs", appName)
}
func startShortcut() string   { return filepath.Join(folder(windows.FOLDERID_Programs), appName+".lnk") }
func deskShortcut() string    { return filepath.Join(folder(windows.FOLDERID_Desktop), appName+".lnk") }
func exists(p string) bool    { _, err := os.Stat(p); return err == nil }
func has(switch1 string) bool { return slices.Contains(os.Args[1:], switch1) }

// openInstaller runs the installer, if that's what this file was opened as.
func openInstaller() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	n := &installer{result: make(chan error, 1)}
	switch {
	case has("--uninstall"):
		n.removing, n.work = true, takeOut
	case strings.Contains(strings.ToLower(filepath.Base(self)), "setup"):
		n.update = exists(filepath.Join(homeDir(), exeName))
		n.tick = !n.update || exists(deskShortcut())
		n.work = putIn
	default:
		return false
	}
	if has("--quiet") { // for scripts
		if err := n.work(n.tick); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return true
	}
	(&hub{guest: n, scanWake: make(chan struct{}, 1)}).run()
	return true
}

func putIn(desktop bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := quitOther(); err != nil {
		return err
	}
	dir := homeDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	exe := filepath.Join(dir, exeName)
	if err := copyFile(self, exe+".new"); err != nil {
		return err
	}
	if err := swap(exe+".new", exe); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "Licences.txt"), licences, 0o644); err != nil {
		return err
	}
	if err := shortcut(startShortcut(), exe); err != nil {
		return err
	}
	if desktop {
		if err := shortcut(deskShortcut(), exe); err != nil {
			log.Print("desktop icon: ", err)
		}
	} else {
		os.Remove(deskShortcut())
	}
	if err := register(dir, exe); err != nil {
		return err
	}
	log.Print("installed in ", dir)
	if has("--quiet") {
		return nil
	}
	cmd := exec.Command(exe)
	cmd.Dir = dir
	return cmd.Start()
}

// register puts Porthole on Windows' list of installed apps.
func register(dir, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	quoted := `"` + exe + `"`
	for name, s := range map[string]string{
		"DisplayName": appName, "DisplayVersion": version, "DisplayIcon": exe, "Publisher": appName, "InstallLocation": dir,
		"UninstallString": quoted + " --uninstall", "QuietUninstallString": quoted + " --uninstall --quiet",
		"URLInfoAbout": homePage, "InstallDate": time.Now().Format("20060102"),
	} {
		err = errors.Join(err, k.SetStringValue(name, s))
	}
	size := uint32(0)
	if i, e := os.Stat(exe); e == nil {
		size = uint32(i.Size() >> 10)
	}
	return errors.Join(err, k.SetDWordValue("EstimatedSize", size), k.SetDWordValue("NoModify", 1), k.SetDWordValue("NoRepair", 1))
}

func takeOut(forget bool) error {
	if err := quitOther(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	os.Remove(startShortcut())
	os.Remove(deskShortcut())
	dir := homeDir()
	exe := filepath.Join(dir, exeName)
	if strings.EqualFold(self, exe) {
		// A program can't delete itself while it runs, but it can move out. Windows
		// clears this folder by itself.
		if err := os.Rename(exe, filepath.Join(os.TempDir(), fmt.Sprintf("Porthole removed %d.exe", time.Now().Unix()))); err != nil {
			return err
		}
	} else if err := os.Remove(exe); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, name := range []string{"Licences.txt", exeName + ".new", exeName + ".old"} {
		os.Remove(filepath.Join(dir, name))
	}
	os.Chdir(os.TempDir()) // or Windows keeps the folder
	os.Remove(dir)         // only when nothing else is in it
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && err != registry.ErrNotExist {
		return err
	}
	if forget {
		log.SetOutput(io.Discard)
		return os.RemoveAll(dataDir())
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// swap puts a new file in the place of an old one that may still be closing.
func swap(from, to string) error {
	var err error
	for range 20 {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	os.Remove(from)
	return err
}

// quitOther closes a Porthole that is running, whatever its version.
func quitOther() error {
	for range 5 {
		name, _ := windows.UTF16PtrFromString(trayClass)
		hwnd, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(name)), 0)
		if hwnd == 0 {
			return nil
		}
		var pid uint32
		procWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, pid)
		if err != nil {
			return errors.New("Porthole is still open. Quit it from its icon by the clock, then try again.")
		}
		procPostMessage.Call(hwnd, wmQuit, 0, 0)
		if r, _ := windows.WaitForSingleObject(h, 2500); r != windows.WAIT_OBJECT_0 { // older versions don't know that message
			windows.TerminateProcess(h, 0)
			windows.WaitForSingleObject(h, 2500)
		}
		windows.CloseHandle(h)
	}
	return errors.New("Porthole is still open. Quit it from its icon by the clock, then try again.")
}

// shortcut makes a .lnk file with the part of Windows that knows how.
func shortcut(path, exe string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == windows.Errno(1) {
		defer windows.CoUninitialize()
	}
	var link, file *comObj
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(iidShellLink)), uintptr(unsafe.Pointer(&link)))
	if failed(hr) {
		return hrErr("shortcut", hr)
	}
	defer link.release()
	for method, s := range map[int]string{20: exe, 9: filepath.Dir(exe), 7: "Your Bambu Lab printer's camera on your desktop"} { // SetPath, SetWorkingDirectory, SetDescription
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			return err
		}
		if hr := link.call(method, uintptr(unsafe.Pointer(p))); failed(hr) {
			return hrErr("shortcut", hr)
		}
	}
	if hr := link.call(0, uintptr(unsafe.Pointer(iidPersistFile)), uintptr(unsafe.Pointer(&file))); failed(hr) {
		return hrErr("shortcut", hr)
	}
	defer file.release()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if hr := file.call(6, uintptr(unsafe.Pointer(p)), 1); failed(hr) { // Save
		return hrErr("shortcut", hr)
	}
	return nil
}
