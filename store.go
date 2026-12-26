package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// target is one printer: where it is, who it is, and the code that opens it.
type target struct {
	host, serial, code string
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
	Others []saved `json:"other_printers,omitempty"` // used before, newest first
	OnTop  bool    `json:"on_top"`
	Place  []int   `json:"window,omitempty"` // x, y, width, height
	Max    bool    `json:"maximised,omitempty"`

	AlertsOff bool `json:"alerts_off,omitempty"`
	KeepAlive bool `json:"camera_on_while_printing,omitempty"`
	Details   bool `json:"show_details,omitempty"`
	TrayTold  bool `json:"tray_explained,omitempty"`
	Fill      bool `json:"fill_window,omitempty"`
	LockShape bool `json:"lock_shape,omitempty"`

	cur    target
	others []target
}

type saved struct {
	Host   string `json:"printer"`
	Serial string `json:"serial"`
	Locked []byte `json:"code_locked"`
}

func (s saved) open() target {
	t := target{host: s.Host, serial: s.Serial}
	if len(s.Locked) > 0 {
		plain, err := unlock(s.Locked)
		if err != nil {
			log.Print("saved code can't be opened on this PC: ", err)
		}
		t.code = string(plain)
	}
	return t
}

func (t target) close() saved {
	s := saved{Host: t.host, Serial: t.serial}
	if t.code != "" {
		locked, err := lock([]byte(t.code))
		if err != nil {
			log.Print("code not saved: ", err)
		}
		s.Locked = locked
	}
	return s
}

// known returns the printer with its saved code, if it has been used before.
func (s *settings) known(t target) (target, bool) {
	for _, k := range append([]target{s.cur}, s.others...) {
		if k.host != "" && k.code != "" && k.same(t) {
			return k, true
		}
	}
	return target{}, false
}

// switchTo makes t the printer to watch and keeps the one before it.
func (s *settings) switchTo(t target) {
	old := s.cur
	s.cur = t
	if old.host != "" && old.code != "" && !old.same(t) {
		s.others = append([]target{old}, s.others...)
	}
	s.others = slices.DeleteFunc(s.others, t.same)
	if len(s.others) > 8 {
		s.others = s.others[:8]
	}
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
	if err != nil {
		return s
	}
	if err := json.Unmarshal(b, &s); err != nil {
		log.Print("settings not readable, starting fresh: ", err)
		return settings{}
	}
	s.cur = s.saved.open()
	for _, o := range s.Others {
		s.others = append(s.others, o.open())
	}
	return s
}

func (s settings) save() {
	s.saved = s.cur.close()
	s.Others = nil
	for _, o := range s.others {
		s.Others = append(s.Others, o.close())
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
