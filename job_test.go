package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func report(t *testing.T, f *feed, s string) job {
	t.Helper()
	if !f.add([]byte(s)) {
		t.Fatal("not taken: ", s)
	}
	return f.job(time.Now())
}

func TestJob(t *testing.T) {
	var f feed
	j := report(t, &f, `{"print":{"gcode_state":"RUNNING","mc_percent":49,"mc_remaining_time":"117","layer_num":59,"total_layer_num":120,"subtask_name":"Clock",
		"device":{"extruder":{"state":33042,"info":[{"id":0,"temp":38},{"id":1,"temp":14418140}]},"bed":{"info":{"temp":3604535}},"ctc":{"info":{"temp":31}}},
		"ams":{"tray_now":"2","ams":[{"id":"0","humidity_raw":"21","tray":[{"id":"0","tray_type":"PLA","tray_color":"C12E1FFF","remain":45},{"id":"1"},{"id":"2","tray_type":"PETG","tray_color":"FFFFFFFF","remain":-1}]},{"id":"128","tray":[{"id":"0","tray_type":"PA"}]}]}}}`)
	if j.percent != 49 || j.minutes != 117 || !j.printing() || j.line(time.Now()) != "49%  ·  1 h 57 min left" {
		t.Errorf("job: %+v %q", j, j.line(time.Now()))
	}
	if len(j.nozzles) != 2 || j.nozzles[0].name != "Left" || j.nozzles[0].heat != (heat{220, 220}) || !j.nozzles[0].active || j.nozzles[1].heat != (heat{38, 0}) {
		t.Errorf("nozzles: %+v", j.nozzles)
	}
	if *j.bed != (heat{55, 55}) || j.chamber.now != 31 {
		t.Errorf("bed %+v chamber %+v", j.bed, j.chamber)
	}
	if len(j.ams) != 2 || j.ams[0].slots[1].kind != "" || !j.ams[0].slots[2].active || j.ams[0].slots[0].colour.R != 0xC1 || j.ams[1].slots[0].active {
		t.Errorf("ams: %+v", j.ams)
	}
	// Later messages may carry only what changed.
	j = report(t, &f, `{"print":{"mc_percent":50}}`)
	if j.percent != 50 || j.name != "Clock" || len(j.nozzles) != 2 {
		t.Errorf("after a partial report: %+v", j)
	}
	if f.add([]byte(`{"info":{}}`)) || f.add([]byte(`nonsense`)) {
		t.Error("took something that isn't a report")
	}
	report(t, &f, `{"print":{"ams":[],"device":7,"hms":"x","mc_percent":null,"print_error":{}}}`) // must not crash
}

func TestAlerts(t *testing.T) {
	now := time.Now()
	at := func(state string, problems ...string) job {
		now = now.Add(time.Second)
		return job{state: state, percent: 49, name: "Clock", at: now, problems: problems}
	}
	var a alarm
	last := job{}
	step := func(want string, next job) {
		t.Helper()
		got := a.news(last, next)
		last = next
		title := ""
		if len(got) > 0 {
			title = got[0].title
		}
		if title != want || len(got) > 1 {
			t.Errorf("%s %v: got %+v, want %q", next.state, next.problems, got, want)
		}
	}
	const runout = "07008011"
	step("", at("FINISH", runout)) // what's there at the start isn't news
	step("", at("RUNNING", runout))
	step("Print paused at 49%", at("PAUSE", "0300800B"))
	step("", at("PAUSE", "0300800B"))
	step("", at("RUNNING"))
	step("", at("RUNNING", "0300800B")) // came and went: once is enough
	step("The printer reports a problem", at("RUNNING", "03008010"))
	step("", at("RUNNING", "FFFFFFFF")) // no text for it
	step("Print finished", at("FINISH"))
	step("", at("IDLE"))
	step("", at("PREPARE"))
	step("Print cancelled at 49%", at("FAILED", cancelled))
	step("", at("RUNNING"))
	step("Print failed at 49%", at("FAILED"))
}

func TestErrorTexts(t *testing.T) {
	if n := len(errorTable()); n < 7000 {
		t.Errorf("only %d texts", n)
	}
}

func TestPrinters(t *testing.T) {
	a, b := target{"10.0.0.1", "A", "aaaa", ""}, target{"10.0.0.2", "B", "bbbb", ""}
	var s settings
	s.remember(a)
	s.remember(b)
	if !slices.Equal(s.printers, []target{a, b}) {
		t.Fatalf("%+v", s.printers)
	}
	if k, ok := s.find(target{host: "10.0.0.9", serial: "A"}); !ok || k.code != "aaaa" {
		t.Fatal("a printer with a new address lost its code")
	}
	a.host = "10.0.0.9"
	if s.remember(a); !slices.Equal(s.printers, []target{a, b}) {
		t.Fatalf("%+v", s.printers)
	}
	if k, ok := s.byID("B"); !ok || k != b {
		t.Fatal(k)
	}
}

func home(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
}

func TestSettingsSurvive(t *testing.T) {
	home(t)
	var s settings
	s.remember(target{"10.0.0.1", "A", "aaaa", "key1 key2"})
	s.remember(target{"10.0.0.2", "B", "bbbb", ""})
	s.Widgets = []tile{{Printer: "A", Size: small, Width: 500, OnTop: true, Place: []int{-40, 7}}, {Printer: "B", Size: large, Width: 340, Blind: true}}
	s.KeepAlive = true
	s.save()
	r := loadSettings()
	if !slices.Equal(r.printers, s.printers) || !reflect.DeepEqual(r.Widgets, s.Widgets) || !r.KeepAlive || r.AlertsOff {
		t.Fatalf("%+v", r)
	}
}

// Whoever used version 1 or 2 keeps their printer, code and place.
func TestOldSettings(t *testing.T) {
	home(t)
	code, err := lock([]byte("aaaa"))
	if err != nil {
		t.Skip(err)
	}
	locked := base64.StdEncoding.EncodeToString(code)
	for _, old := range []string{
		`{"printer":"10.0.0.1","serial":"A","code_locked":"` + locked + `"}`,
		`{"printer":"10.0.0.1","serial":"A","code_locked":"` + locked + `","on_top":true,"window":[300,120,700,560],"show_details":true,
		"other_printers":[{"printer":"10.0.0.2","serial":"B","code_locked":"` + locked + `"}]}`,
	} {
		os.WriteFile(filepath.Join(dataDir(), "settings.json"), []byte(old), 0o600)
		for range 2 { // as it was, and once more after we've saved it our way
			s := loadSettings()
			if len(s.printers) == 0 || s.printers[0] != (target{"10.0.0.1", "A", "aaaa", ""}) || len(s.Widgets) != 1 || s.Widgets[0].Printer != "A" {
				t.Fatalf("%+v", s)
			}
			if two := strings.Contains(old, "on_top"); two && (len(s.printers) != 2 || !s.Widgets[0].OnTop || !slices.Equal(s.Widgets[0].Place, []int{300, 120})) {
				t.Fatalf("%+v", s)
			}
			s.save()
		}
	}
}

// The P1 and A series send everything once, then only what changes.
func TestParts(t *testing.T) {
	var f feed
	f.add([]byte(`{"print":{"nozzle_temper":24}}`))
	if f.whole() {
		t.Fatal("one number isn't the whole report")
	}
	f.add([]byte(`{"print":{"gcode_state":"RUNNING","mc_percent":10,"nozzle_temper":220,"bed_temper":60,"bed_target_temper":60,"chamber_temper":5,
		"ams":{"tray_now":"1","ams_exist_bits":"1","tray_exist_bits":"3","ams":[{"id":"0","humidity_raw":"30","tray":[{"id":"0","tray_type":"PLA","tray_color":"FF0000FF","remain":80},{"id":"1","tray_type":"PETG","tray_color":"00FF00FF","remain":50},{"id":"2"},{"id":"3"}]}]}}}`))
	if !f.whole() {
		t.Fatal("that was everything")
	}
	f.add([]byte(`{"print":{"mc_percent":11,"ams":{"ams":[{"id":"0","tray":[{"id":"1","remain":49}]}]}}}`))
	j := f.job(time.Now())
	if j.percent != 11 || len(j.nozzles) != 1 || j.nozzles[0].now != 220 || j.chamber != nil || len(j.ams) != 1 || len(j.ams[0].slots) != 4 {
		t.Fatalf("%+v", j)
	}
	if s := j.ams[0].slots; s[0].kind != "PLA" || s[1].kind != "PETG" || s[1].remain != 49 || !s[1].active || s[2].kind != "" {
		t.Fatalf("%+v", s)
	}
	f.add([]byte(`{"print":{"ams":{"tray_exist_bits":"1"}}}`)) // the second spool comes out
	if s := f.job(time.Now()).ams[0].slots; s[0].kind != "PLA" || s[1].kind != "" {
		t.Fatalf("%+v", s)
	}
}
