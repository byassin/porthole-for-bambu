// Bambu Porthole: a small live window into a Bambu Lab printer.
package main

import (
	"log"
	"os"
	"path/filepath"

	"gioui.org/app"
)

const appName = "Bambu Porthole"

func main() {
	if alreadyOpen() {
		return
	}
	path := filepath.Join(dataDir(), "porthole.log")
	os.Rename(path, path+".old") // keep the run before this one, too
	if f, err := os.Create(path); err == nil {
		log.SetOutput(f)
		crashLog(f) // if it ever crashes, the reason ends up here too
	}
	go func() {
		if err := newUI().loop(); err != nil {
			log.Print("window: ", err)
			os.Exit(1)
		}
		log.Print("closed")
		os.Exit(0)
	}()
	app.Main()
}
