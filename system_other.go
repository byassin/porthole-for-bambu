//go:build !windows && !darwin

package main

// Linux is only used to develop and test; there is no tray here.

import (
	"log"
	"os"

	"gioui.org/app"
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

type nativeWindow struct{}

func (*nativeWindow) attach(app.ViewEvent, []int, bool, bool) {}
func (*nativeWindow) resettle()                               {}
func (*nativeWindow) place() ([]int, bool, bool)              { return nil, false, false }
func (*nativeWindow) hidden() bool                            { return false }
func (*nativeWindow) canHide() bool                           { return false }
func (*nativeWindow) setOnTop(bool)                           {}
func (*nativeWindow) setShape(float32)                        {}
func (*nativeWindow) show()                                   {}
func (*nativeWindow) hide()                                   {}
func (*nativeWindow) toggle()                                 {}
func (*nativeWindow) close()                                  { os.Exit(0) }

type trayHooks struct {
	open, toggle, quit func()
	options            func() (alerts, keep bool)
	flip               func(id int)
	leaving            func()
}

type tray struct{}

func (*tray) start(trayHooks) {}
func (*tray) tip(string)      {}
func (*tray) notify(a alert)  { log.Printf("would show: %s / %s", a.title, a.body) }
func (*tray) stop()           {}
