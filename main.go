// Porthole for Bambu: a live window into a Bambu Lab printer.
package main

import (
	"log"
	"os"
	"path/filepath"
)

const (
	appName = "Porthole for Bambu"
	version = "3.4.1"
)

func main() {
	if openInstaller() {
		return
	}
	if alreadyOpen() {
		return
	}
	path := filepath.Join(dataDir(), "porthole.log")
	os.Rename(path, path+".old") // keep the run before this one, too
	if f, err := os.Create(path); err == nil {
		log.SetOutput(f)
		crashLog(f) // if it ever crashes, the reason ends up here too
	}
	newHub().run()
}
