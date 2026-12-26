//go:build !windows && !darwin

package main

// Linux is only used to develop and test; there is no tray here.

import (
	"image"
	"image/png"
	"log"
	"os"
)

const (
	trayWords     = "Porthole keeps running."
	closeWords    = "Closing the window quits too."
	networkWords  = ""
	shortcutWords = "Scroll to zoom, drag to move, double-click for full screen."

	menuAlerts, menuKeep = 2, 3
)

func lock(b []byte) ([]byte, error)   { return b, nil }
func unlock(b []byte) ([]byte, error) { return b, nil }
func alreadyOpen() bool               { return false }
func crashLog(*os.File)               {}

func wallpaperName() string { return os.Getenv("PORTHOLE_WALL") }

func wallpaper(name string) image.Image {
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

type trayHooks struct {
	open, toggle, add, quit func()
	options                 func() (alerts, keep bool)
	flip                    func(id int)
}

type tray struct{}

func (*tray) start(trayHooks) {}
func (*tray) tip(string)      {}
func (*tray) notify(a alert)  { log.Printf("would show: %s / %s", a.title, a.body) }
func (*tray) stop()           {}
