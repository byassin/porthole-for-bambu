package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// target is one printer: where it is, who it is, the code that opens it, and
// the keys that prove it's the one (see trust.go).
type target struct {
	host, serial, code, keys string
}

// same goes by serial number, since a router can hand out new addresses.
func (t target) same(o target) bool {
	if t.serial != "" && o.serial != "" {
		return t.serial == o.serial
	}
	return t.host != "" && t.host == o.host
}

// settings live in %APPDATA%\Porthole. Access codes are locked with Windows'
// own encryption, so the file is useless to another person or another PC.
type settings struct {
	saved
	Others  []saved `json:"other_printers,omitempty"` // newest first
	Widgets []tile  `json:"widgets,omitempty"`

	AlertsOff bool `json:"alerts_off,omitempty"`
	KeepAlive bool `json:"camera_on_while_printing,omitempty"`
	TrayTold  bool `json:"tray_explained,omitempty"`
	NoTwins   bool `json:"twin_cards_removed,omitempty"`

	// From version 2, read once.
	OldPlace []int `json:"window,omitempty"`
	OldOnTop bool  `json:"on_top,omitempty"`

	printers []target // the main one first
}

// tile is one floating widget: what it shows, and where.
type tile struct {
	Printer string `json:"printer"` // its serial number, or address if that isn't known
	Size    int    `json:"size"`    // small, medium, large
	Blind   bool   `json:"no_camera,omitempty"`
	OnTop   bool   `json:"on_top,omitempty"`
	Place   []int  `json:"place,omitempty"` // left and top on the screen, in its pixels
	Width   int    `json:"width,omitempty"` // in the units of a normal screen
	Quiet   bool   `json:"hide_buttons,omitempty"`
}

const (
	small, middle, large = 0, 1, 2

	maxWidth = 2400
)

// The widths of a widget's cards, in the units of a normal screen.
func (t tile) least() int {
	if t.Blind {
		return 230
	}
	return 240
}

func (t tile) usual() int {
	switch {
	case !t.Blind:
		return 400
	case t.Size == small:
		return 250
	}
	return 340
}

type saved struct {
	Host   string `json:"printer"`
	Serial string `json:"serial"`
	Locked []byte `json:"code_locked"`
	Keys   string `json:"certificate_keys,omitempty"`
}

func (s saved) open() target {
	t := target{host: s.Host, serial: s.Serial, keys: s.Keys}
	if len(s.Locked) > 0 {
		plain, err := unlock(s.Locked)
		if err != nil {
			log.Print("saved code can't be opened on this computer: ", err)
		}
		t.code = string(plain)
	}
	return t
}

func (t target) close() saved {
	s := saved{Host: t.host, Serial: t.serial, Keys: t.keys}
	if t.code != "" {
		locked, err := lock([]byte(t.code))
		if err != nil {
			log.Print("code not saved: ", err)
		}
		s.Locked = locked
	}
	return s
}

func (t target) id() string {
	if t.serial != "" {
		return t.serial
	}
	return t.host
}

// find returns the saved printer that t is, if there is one.
func (s *settings) find(t target) (target, bool) {
	for _, k := range s.printers {
		if k.same(t) {
			return k, true
		}
	}
	return target{}, false
}

func (s *settings) byID(id string) (target, bool) {
	for _, k := range s.printers {
		if id != "" && (k.serial == id || k.host == id) {
			return k, true
		}
	}
	return target{}, false
}

// remember saves a printer, or what's new about it, and returns the name it
// went by before.
func (s *settings) remember(t target) (old string) {
	i := slices.IndexFunc(s.printers, t.same)
	if i < 0 {
		s.printers = append(s.printers, t)
		return ""
	}
	old = s.printers[i].id()
	s.printers[i] = t
	return old
}

func dataDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "Porthole")
	os.MkdirAll(dir, 0o700)
	return dir
}

func loadSettings() (s settings) {
	b, err := os.ReadFile(filepath.Join(dataDir(), "settings.json"))
	if err == nil {
		if err := json.Unmarshal(b, &s); err != nil {
			log.Print("settings not readable, starting fresh: ", err)
			s = settings{}
		}
	}
	for _, o := range append([]saved{s.saved}, s.Others...) {
		if o.Host != "" {
			s.printers = append(s.printers, o.open())
		}
	}
	if len(s.Widgets) == 0 {
		w := tile{Size: large, OnTop: s.OldOnTop}
		if len(s.OldPlace) == 4 {
			w.Place = s.OldPlace[:2]
		}
		if len(s.printers) > 0 {
			w.Printer = s.printers[0].id()
		}
		s.Widgets = []tile{w}
	}
	if !s.NoTwins {
		s.Widgets = withoutTwins(s.Widgets)
		s.NoTwins = true
	}
	for i := range s.Widgets {
		w := &s.Widgets[i]
		w.Size = max(small, min(large, w.Size))
		if w.Width == 0 {
			w.Width = w.usual()
		}
		w.Width = max(w.least(), min(maxWidth, w.Width))
	}
	s.OldPlace, s.OldOnTop = nil, false
	return s
}

func (s settings) save() {
	s.saved, s.Others = saved{}, nil
	for i, p := range s.printers {
		if i == 0 {
			s.saved = p.close()
		} else {
			s.Others = append(s.Others, p.close())
		}
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	path := filepath.Join(dataDir(), "settings.json")
	err := os.WriteFile(path+".new", b, 0o600)
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	if err != nil {
		log.Print("settings not saved: ", err)
	}
}

// withoutTwins drops the print cards that "Pop the camera out" left behind up
// to version 3.1: the ones for a printer whose camera has a widget too. It's
// done once, so one that is added on purpose later stays.
func withoutTwins(list []tile) []tile {
	return slices.DeleteFunc(slices.Clone(list), func(t tile) bool {
		return t.Blind && slices.ContainsFunc(list, func(o tile) bool { return !o.Blind && o.Printer == t.Printer })
	})
}
