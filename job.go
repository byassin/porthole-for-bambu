package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"log"
	"math"
	"net"
	"reflect"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The printer publishes what it is doing over MQTT on port 8883, with the same
// login as the camera. Porthole listens; the only thing it ever sends is a
// request for that same report.

type job struct {
	state   string // RUNNING, PREPARE, PAUSE, FINISH, FAILED, IDLE...
	name    string
	percent int
	minutes int
	layer   int
	layers  int
	at      time.Time

	nozzles  []nozzle
	bed      *heat
	chamber  *heat
	ams      []amsUnit
	problems []string // error codes the printer is showing
}

type heat struct{ now, target int }

type nozzle struct {
	heat
	name   string
	active bool
}

type amsUnit struct {
	id       int
	humidity int // percent, -1 when not reported
	slots    []slot
}

type slot struct {
	kind   string // PLA, PETG... or nothing for an empty slot
	colour color.NRGBA
	remain int // percent, -1 when not known
	active bool
}

// printing includes paused: the job is still on the bed.
func (j job) printing() bool {
	switch j.state {
	case "RUNNING", "PREPARE", "PAUSE", "SLICING", "INIT":
		return true
	}
	return false
}

const (
	keepAlive = 30
	maxPacket = 4 << 20
)

// feed keeps the whole report, since some messages carry only what changed.
type feed struct{ all map[string]any }

// Nothing real comes close to these. They only stop a report without end.
const (
	maxNames = 1000
	maxItems = 64
)

func (f *feed) add(payload []byte) bool {
	var m struct {
		Print map[string]any `json:"print"`
	}
	if json.Unmarshal(payload, &m) != nil || m.Print == nil {
		return false
	}
	if f.all == nil {
		f.all = map[string]any{}
	}
	merge(f.all, m.Print, !(&feed{m.Print}).whole())
	return true
}

// whole says whether everything has been heard at least once.
func (f *feed) whole() bool {
	return f.all["gcode_state"] != nil && f.all["mc_percent"] != nil && f.all["ams"] != nil && (f.all["bed_temper"] != nil || f.all["device"] != nil)
}

// merge puts a report over the last one. When it's only a part, a list in it may
// be a part too: its items are matched by their numbers.
func merge(into, from map[string]any, part bool) {
	for k, v := range from {
		switch v := v.(type) {
		case map[string]any:
			if old, ok := into[k].(map[string]any); ok {
				merge(old, v, part)
				continue
			}
		case []any:
			if old, ok := into[k].([]any); ok && part && numbered(v) && numbered(old) {
				into[k] = mergeList(old, v)
				continue
			}
		}
		if _, ok := into[k]; ok || len(into) < maxNames {
			into[k] = v
		}
	}
}

func numbered(l []any) bool {
	for _, x := range l {
		if m, ok := x.(map[string]any); !ok || m["id"] == nil {
			return false
		}
	}
	return len(l) > 0
}

func mergeList(old, news []any) []any {
	for _, x := range news {
		m := x.(map[string]any)
		i := slices.IndexFunc(old, func(o any) bool { return num(o.(map[string]any)["id"], -1) == num(m["id"], -2) })
		if i < 0 {
			if len(old) < maxItems {
				old = append(old, m)
			}
		} else {
			merge(old[i].(map[string]any), m, true)
		}
	}
	return old
}

// bits reads the printer's lists of what is there, like "1f".
func bits(v any) (uint64, bool) {
	n, err := strconv.ParseUint(plain(v), 16, 64)
	return n, err == nil
}

// num takes 64, 64.0 or "64": printers and firmware versions differ.
func num(v any, or int) int {
	switch v := v.(type) {
	case float64:
		if v > -1e15 && v < 1e15 {
			return int(math.Round(v))
		}
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > -1e15 && f < 1e15 {
			return int(math.Round(f))
		}
	}
	return or
}

func dict(v any, path ...string) map[string]any {
	m, _ := v.(map[string]any)
	for _, k := range path {
		m, _ = m[k].(map[string]any)
	}
	return m
}

func list(v any) (out []map[string]any) {
	l, _ := v.([]any)
	for _, x := range l {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return
}

func short(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

func plain(v any) string { s, _ := v.(string); return strings.TrimSpace(s) }

// packed splits a two-in-one temperature: target in the high half, current in the low.
func packed(v any) (heat, bool) {
	n := num(v, -1)
	return heat{n & 0xFFFF, n >> 16 & 0xFFFF}, n >= 0
}

func (f *feed) job(now time.Time) job {
	p := f.all
	j := job{state: strings.ToUpper(plain(p["gcode_state"])), name: short(plain(p["subtask_name"])), at: now,
		percent: max(0, min(100, num(p["mc_percent"], 0))), minutes: max(0, min(100*24*60, num(p["mc_remaining_time"], 0))),
		layer: num(p["layer_num"], 0), layers: num(p["total_layer_num"], 0)}

	dev := dict(p["device"])
	if info := list(dict(dev["extruder"])["info"]); len(info) > 1 { // two nozzles
		active := num(dict(dev["extruder"])["state"], 0) >> 4 & 0xF
		for _, e := range info {
			id := num(e["id"], -1)
			if h, ok := packed(e["temp"]); ok && (id == 0 || id == 1) {
				j.nozzles = append(j.nozzles, nozzle{h, [2]string{"Right", "Left"}[id], id == active})
			}
		}
		sort.Slice(j.nozzles, func(a, b int) bool { return j.nozzles[a].name < j.nozzles[b].name })
	} else if t := num(p["nozzle_temper"], -1); t >= 0 {
		j.nozzles = []nozzle{{heat{t, num(p["nozzle_target_temper"], 0)}, "Nozzle", true}}
	}
	if h, ok := packed(dict(dev["bed"], "info")["temp"]); ok {
		j.bed = &h
	} else if t := num(p["bed_temper"], -1); t >= 0 {
		j.bed = &heat{t, num(p["bed_target_temper"], 0)}
	}
	if h, ok := packed(dict(dev["ctc"], "info")["temp"]); ok {
		j.chamber = &h
	} else if t := num(p["chamber_temper"], 0); t > 0 && t != 5 { // printers without a sensor say 5
		j.chamber = &heat{t, 0}
	}

	ams := dict(p["ams"])
	in := num(ams["tray_now"], 255)
	units, haveUnits := bits(ams["ams_exist_bits"])
	trays, haveTrays := bits(ams["tray_exist_bits"])
	for _, u := range list(ams["ams"]) {
		id := num(u["id"], 0)
		if id < 0 || id > 255 || len(j.ams) == maxItems {
			continue
		}
		if haveUnits && id < 4 && units>>id&1 == 0 {
			continue
		}
		unit := amsUnit{id: id, humidity: num(u["humidity_raw"], -1)}
		for _, t := range list(u["tray"]) {
			n := num(t["id"], 0)
			if n < 0 || n > 255 || len(unit.slots) == maxItems {
				continue
			}
			where := id*4 + n
			if id >= 128 { // the single-slot AMS HT
				where = id
			}
			s := slot{kind: short(plain(t["tray_type"])), remain: num(t["remain"], -1), active: in == where}
			if c, err := hex.DecodeString(plain(t["tray_color"])); err == nil && len(c) == 4 && c[3] > 0 {
				s.colour = color.NRGBA{c[0], c[1], c[2], 255}
			}
			if haveTrays && id < 4 && n < 4 && trays>>(id*4+n)&1 == 0 { // taken out since
				s = slot{remain: -1}
			}
			unit.slots = append(unit.slots, s)
		}
		j.ams = append(j.ams, unit)
	}

	if n := num(p["print_error"], 0); n > 0 {
		j.problems = append(j.problems, fmt.Sprintf("%08X", n))
	}
	for _, h := range list(p["hms"]) {
		if len(j.problems) == maxItems {
			break
		}
		attr, code := num(h["attr"], 0), num(h["code"], 0)
		if sev := code >> 16; attr > 0 && sev >= 1 && sev <= 3 { // 4 is only a tip
			j.problems = append(j.problems, fmt.Sprintf("%08X%08X", attr, code))
		}
	}
	return j
}

var errJobCode = errors.New("access code refused")

// signIn opens the status feed. Its answer is also the surest word on whether
// the code is right.
func signIn(ctx context.Context, t target) (*tls.Conn, *bufio.Reader, error) {
	c, err := dialKnown(ctx, t, "8883")
	if err != nil {
		return nil, nil, err
	}
	good := false
	defer func() {
		if !good {
			c.NetConn().Close()
		}
	}()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)

	id := make([]byte, 6)
	rand.Read(id)
	hello := append(str("MQTT"), 4, 0xC2, 0, keepAlive)
	hello = append(hello, str("porthole-"+hex.EncodeToString(id))...)
	hello = append(append(hello, str("bblp")...), str(t.code)...)
	if err := send(c, 0x10, hello); err != nil {
		return nil, nil, err
	}
	kind, body, err := receive(r)
	if err != nil {
		return nil, nil, err
	}
	if kind>>4 != 2 || len(body) < 2 {
		return nil, nil, errors.New("unexpected answer to the login")
	}
	if body[1] == 4 || body[1] == 5 {
		return nil, nil, errJobCode
	}
	if body[1] != 0 {
		return nil, nil, fmt.Errorf("login refused (%d)", body[1])
	}
	good = true
	return c, r, nil
}

// follow reports what the printer is doing until ctx ends or the line drops.
func follow(ctx context.Context, t target, tell func(job)) error {
	c, r, err := signIn(ctx, t)
	if err != nil {
		return err
	}
	defer c.NetConn().Close()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	if err := send(c, 0x82, append(append([]byte{0, 1}, str("device/"+t.serial+"/report")...), 0)); err != nil {
		return err
	}

	var all feed
	started, pinged, asked := time.Now(), time.Now(), false
	heard := time.Now()
	for {
		// Wake now and then without losing our place inside a packet.
		c.SetReadDeadline(time.Now().Add(3100 * time.Millisecond))
		_, err := r.Peek(1)
		now := time.Now()
		if now.Sub(pinged) > keepAlive*time.Second/2 {
			if err := send(c, 0xC0, nil); err != nil {
				return err
			}
			pinged = now
		}
		// Most printers send everything every second. The P1 and A series send only
		// what changes, so those are asked once for the rest.
		if !asked && !all.whole() && now.Sub(started) > 3*time.Second {
			asked = true
			ask := append(str("device/"+t.serial+"/request"), `{"pushing":{"sequence_id":"0","command":"pushall"}}`...)
			if err := send(c, 0x30, ask); err != nil {
				return err
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() && now.Sub(heard) < 2*keepAlive*time.Second {
				continue
			}
			return err
		}
		c.SetReadDeadline(now.Add(20 * time.Second))
		kind, body, err := receive(r)
		if err != nil {
			return err
		}
		heard = time.Now()
		switch kind >> 4 {
		case 9:
			if len(body) > 2 && body[2] == 0x80 {
				return errors.New("status feed refused")
			}
		case 3:
			if len(body) < 2 {
				continue
			}
			at := 2 + int(binary.BigEndian.Uint16(body))
			if kind&6 != 0 {
				at += 2
			}
			if at <= len(body) && all.add(body[at:]) {
				if j := all.job(heard); j.state != "" {
					tell(j)
				}
			}
		}
	}
}

func str(s string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...)
}

func send(w io.Writer, kind byte, body []byte) error {
	if c, ok := w.(net.Conn); ok {
		c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	}
	p := append([]byte{kind}, binary.AppendUvarint(nil, uint64(len(body)))...)
	_, err := w.Write(append(p, body...))
	return err
}

func receive(r *bufio.Reader) (byte, []byte, error) {
	kind, err := r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, nil, err
	}
	if n > maxPacket {
		return 0, nil, errors.New("report too large")
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	return kind, body, err
}

// followSafely turns a crash over a report into one more reconnect.
func followSafely(ctx context.Context, t target, tell func(job)) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%v\n%s", p, debug.Stack())
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return follow(ctx, t, tell)
}

// followJob keeps the print's progress coming beside the picture, hidden or
// not, so alerts work. When it can't, the picture carries on alone.
func (e *engine) followJob() {
	waits := []time.Duration{3, 5, 10, 30, 60}
	fails, last := 0, ""
	for e.life.Err() == nil {
		ctx, cancel := context.WithCancel(e.life)
		e.mu.Lock()
		e.jobCancel = cancel
		t, new := e.t, e.trial != nil
		e.mu.Unlock()
		if t.host == "" || t.code == "" || new { // a new printer shows its picture first
			wait(e.jobWake, time.Minute)
			cancel()
			continue
		}
		first := true
		t, err := e.introduce(ctx)
		if err == nil && t.serial == "" {
			wait(e.jobWake, time.Minute)
			cancel()
			continue
		}
		hear := func(j job) {
			if first {
				log.Printf("print status: %s %d%% %d min, %d nozzles, %d AMS", j.state, j.percent, j.minutes, len(j.nozzles), len(j.ams))
				first, fails, last = false, 0, ""
				e.settled()
			}
			e.hear(ctx, j)
		}
		if err == nil {
			if err = followSafely(ctx, t, hear); errors.Is(err, errStranger) {
				err = e.doubt(ctx, t)
			}
		}
		ours := ctx.Err() != nil
		cancel()
		if ours {
			continue
		}
		if s := t.hide(err); s != last {
			log.Print("print status: ", s)
			last = s
		}
		wait(e.jobWake, waits[min(fails, len(waits)-1)]*time.Second)
		fails++
	}
}

func (e *engine) hear(ctx context.Context, j job) {
	e.mu.Lock()
	if ctx.Err() != nil {
		e.mu.Unlock()
		return // about a printer we just left
	}
	old := e.job
	e.job = j
	news := e.alarm.news(old, j)
	e.mu.Unlock()
	on := !e.hub.settings().AlertsOff
	was := old
	was.at = j.at
	if !reflect.DeepEqual(was, j) || j.at.Sub(old.at) > jobFresh {
		e.hub.redraw(e)
		e.hub.tray.tip(j.line(j.at))
	}
	for _, n := range news {
		log.Printf("alert (%v): %s", on, n.title)
		if on {
			e.hub.tray.notify(n)
		}
	}
}

func wait(wake <-chan struct{}, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-wake:
	case <-t.C:
	}
}

// hide keeps the access code out of the log.
func (t target) hide(err error) string {
	if t.code == "" {
		return err.Error()
	}
	return strings.ReplaceAll(err.Error(), t.code, "(code)")
}
