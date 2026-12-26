//go:build windows

package main

import (
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	_ "golang.org/x/image/bmp"
	"golang.org/x/sys/windows"
)

var (
	procSystemParameters = user32.NewProc("SystemParametersInfoW")
	procGetSysColor      = user32.NewProc("GetSysColor")
)

// wallpaperName says which wallpaper is up, so a new one is noticed.
func wallpaperName() string {
	var buf [520]uint16
	procSystemParameters.Call(0x73, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])), 0)
	path := windows.UTF16ToString(buf[:])
	copied := filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Themes\TranscodedWallpaper`)
	for _, p := range []string{path, copied} {
		if i, err := os.Stat(p); p != "" && err == nil && !i.IsDir() {
			return fmt.Sprintf("%s|%d", p, i.ModTime().Unix())
		}
		if path == "" { // a plain colour
			break
		}
	}
	c, _, _ := procGetSysColor.Call(1)
	return fmt.Sprintf("colour|%d", c)
}

// wallpaper opens it. It only ever reads the picture to blur it on this PC.
func wallpaper(name string) image.Image {
	path, rest, _ := strings.Cut(name, "|")
	if path != "colour" {
		copied := filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Themes\TranscodedWallpaper`)
		for _, p := range []string{path, copied} { // Windows keeps a copy when the original is in a format of its own
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			img, _, err := image.Decode(f)
			f.Close()
			if err == nil {
				return img
			}
			log.Print("wallpaper: ", err)
		}
		return nil
	}
	var c uint32
	fmt.Sscan(rest, &c)
	return image.NewUniform(color.RGBA{byte(c), byte(c >> 8), byte(c >> 16), 255})
}
