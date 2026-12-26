package main

import (
	"slices"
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

func TestSwitching(t *testing.T) {
	a, b := target{"10.0.0.1", "A", "aaaa"}, target{"10.0.0.2", "B", "bbbb"}
	var s settings
	s.switchTo(a)
	s.switchTo(b)
	if s.cur != b || !slices.Equal(s.others, []target{a}) {
		t.Fatalf("%+v", s)
	}
	moved := target{host: "10.0.0.9", serial: "A"}
	if k, ok := s.known(moved); !ok || k.code != "aaaa" {
		t.Fatal("a printer with a new address lost its code")
	}
	s.switchTo(a)
	if s.cur != a || !slices.Equal(s.others, []target{b}) {
		t.Fatalf("%+v", s)
	}
}

func TestSettingsSurvive(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	var s settings
	s.switchTo(target{"10.0.0.1", "A", "aaaa"})
	s.switchTo(target{"10.0.0.2", "B", "bbbb"})
	s.OnTop, s.Place, s.Fill = true, []int{1, 2, 300, 400}, true
	s.save()
	r := loadSettings()
	if r.cur != s.cur || !slices.Equal(r.others, s.others) || !r.OnTop || !slices.Equal(r.Place, s.Place) || !r.Fill {
		t.Fatalf("%+v", r)
	}
}
