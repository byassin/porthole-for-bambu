package main

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"
)

// hub holds what the widgets share: the saved printers and their engines, the
// tray icon, and the search for printers.
type hub struct {
	mu      sync.Mutex
	set     settings
	engines []*engine
	uis     []*ui
	tray    tray
	leaving bool
	guest   *installer // this is only the installer: it touches no settings

	found    []printer
	scanned  bool
	seekers  int
	scanWake chan struct{}
}

func newHub() *hub {
	return &hub{set: loadSettings(), scanWake: make(chan struct{}, 1)}
}

func (h *hub) settings() settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.set
	s.printers = slices.Clone(s.printers)
	return s
}

// option changes something in the settings, the widgets' own included.
func (h *hub) option(f func(*settings)) {
	h.mu.Lock()
	f(&h.set)
	h.store()
	uis := slices.Clone(h.uis)
	h.mu.Unlock()
	for _, u := range uis {
		u.ask()
	}
}

// store saves everything. Call with the lock held.
func (h *hub) store() {
	if h.guest != nil {
		return
	}
	if len(h.uis) > 0 {
		h.set.Widgets = nil
		for _, u := range h.uis {
			h.set.Widgets = append(h.set.Widgets, u.tile)
		}
	}
	h.set.save()
}

// remember saves a printer and keeps the widgets pointing at it. Call with the
// lock held.
func (h *hub) remember(t target) {
	old := h.set.remember(t)
	for _, u := range h.uis {
		if old != "" && u.tile.Printer == old {
			u.tile.Printer = t.id()
		}
	}
	h.store()
}

// engineFor returns the engine that follows a printer, starting it if needed.
// Call with the lock held.
func (h *hub) engineFor(id string) *engine {
	t, ok := h.set.byID(id)
	if !ok {
		return nil
	}
	for _, e := range h.engines {
		if e.target().same(t) {
			return e
		}
	}
	e := h.newEngine(t, nil)
	h.engines = append(h.engines, e)
	return e
}

// follow turns a widget to a printer.
func (h *hub) follow(u *ui, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	u.tile.Printer = id
	u.eng.Store(h.engineFor(id))
	h.store()
}

// tidy stops the engines that no widget uses any more.
func (h *hub) tidy() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.engines = slices.DeleteFunc(h.engines, func(e *engine) bool {
		used := slices.ContainsFunc(h.uis, func(u *ui) bool { return u.eng.Load() == e })
		if !used {
			e.stop()
		}
		return !used
	})
}

// learnt saves a serial number or a new address.
func (h *hub) learnt(e *engine, t target) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Contains(h.engines, e) { // still on trial
		return
	}
	if k, ok := h.set.find(t); ok {
		t.code = k.code
		h.remember(t)
	}
}

// attempt is a printer being tried. Nothing saved changes until it works.
type attempt struct {
	e    *engine
	over bool
}

// try opens a printer and tells how it went, once. Afresh means its owner says
// that whatever answers at that address is the one, whoever was there before.
func (h *hub) try(t target, afresh bool, done func(target, error)) *attempt {
	h.mu.Lock()
	defer h.mu.Unlock()
	if k, ok := h.set.find(t); ok {
		if afresh {
			t.serial = ""
		} else if t.keys = k.keys; t.serial == "" {
			t.serial = k.serial
		}
		if t.code == "" {
			t.code = k.code
		}
	}
	a := &attempt{}
	var held *engine
	for _, e := range h.engines {
		if !e.target().same(t) {
			continue
		}
		held = e
		if v := e.view(); v.t == t && v.phase == phaseLive { // it's running already
			a.over = true
			go done(t, nil)
			return a
		}
	}
	log.Printf("trying %s", t.host)
	a.e = h.newEngine(t, func(err error) {
		h.mu.Lock()
		if a.over {
			h.mu.Unlock()
			return
		}
		a.over = true
		got := a.e.target()
		if err != nil {
			h.mu.Unlock()
			a.e.stop()
			done(got, err)
			return
		}
		// It works. It takes over from an older engine for the same printer.
		for _, e := range h.engines {
			if e == held || e.target().same(got) {
				held = e
				e.stop()
				for _, u := range h.uis {
					u.eng.CompareAndSwap(e, a.e)
				}
			}
		}
		h.engines = append(slices.DeleteFunc(h.engines, func(e *engine) bool { return e == held }), a.e)
		h.remember(got)
		h.mu.Unlock()
		done(got, nil)
	})
	return a
}

func (h *hub) drop(a *attempt) {
	if a == nil || a.e == nil {
		return
	}
	h.mu.Lock()
	over := a.over
	a.over = true
	h.mu.Unlock()
	if !over {
		a.e.stop()
	}
}

func (h *hub) everyone() []*ui {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.uis)
}

func (h *hub) redraw(e *engine) {
	for _, u := range h.everyone() {
		if u.eng.Load() == e {
			u.ask()
		}
	}
}

func (h *hub) redrawAll() {
	for _, u := range h.everyone() {
		u.ask()
	}
}

// suggest is what "Add a widget" starts with: a printer that no widget shows
// yet, or else only the time left of this one.
func (h *hub) suggest(printer string) tile {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.set.printers {
		if !slices.ContainsFunc(h.uis, func(u *ui) bool { return u.tile.Printer == p.id() }) {
			return tile{Printer: p.id(), Size: middle}
		}
	}
	return tile{Printer: printer, Size: small, Blind: true}
}

// open gets a widget ready; its window comes next.
func (h *hub) open(t tile) *ui {
	u := newUI(h, t)
	h.mu.Lock()
	defer h.mu.Unlock()
	u.eng.Store(h.engineFor(t.Printer))
	h.uis = append(h.uis, u)
	return u
}

func (h *hub) remove(u *ui) {
	h.mu.Lock()
	if len(h.uis) < 2 {
		h.mu.Unlock()
		return
	}
	h.uis = slices.DeleteFunc(h.uis, func(o *ui) bool { return o == u })
	h.store()
	h.mu.Unlock()
	u.native.close()
	h.tidy()
	h.redrawAll()
}

func (h *hub) showAll() {
	for _, u := range h.everyone() {
		u.native.show()
	}
}

// toggle opens the widgets, or puts them away when they are in front.
func (h *hub) toggle() {
	uis := h.everyone()
	if slices.ContainsFunc(uis, func(u *ui) bool { return u.native.inFront() }) {
		for _, u := range uis {
			u.native.hide()
		}
		return
	}
	h.showAll()
}

// seek keeps looking for printers while a setup card is open.
func (h *hub) seek(on bool) {
	h.mu.Lock()
	if on {
		h.seekers++
		h.found, h.scanned = nil, false
	} else {
		h.seekers--
	}
	h.mu.Unlock()
	poke(h.scanWake)
}

func (h *hub) search() {
	for {
		h.mu.Lock()
		looking := h.seekers > 0
		var skip []string // on the list anyway; leave their cameras in peace
		for _, p := range h.set.printers {
			skip = append(skip, p.host)
		}
		h.mu.Unlock()
		if !looking {
			wait(h.scanWake, time.Hour)
			continue
		}
		hosts := slices.DeleteFunc(localHosts(), func(a string) bool { return slices.Contains(skip, a) })
		list := scan(context.Background(), hosts)
		h.mu.Lock()
		h.scanned = true
		if len(list) > 0 {
			h.found = list
		}
		h.mu.Unlock()
		h.redrawAll()
		if len(list) > 0 {
			wait(h.scanWake, time.Hour) // found, leave the network alone
		} else {
			wait(h.scanWake, 5*time.Second)
		}
	}
}

// lookOut notes twice a second which cameras are being watched.
func (h *hub) lookOut() {
	for range time.Tick(500 * time.Millisecond) {
		h.count()
	}
}

func (h *hub) count() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.engines {
		eyes := 0
		for _, u := range h.uis {
			if u.eng.Load() == e && !u.tile.Blind && !h.leaving && !u.native.hidden() {
				eyes++
			}
		}
		e.watchedBy(eyes, h.set.KeepAlive && !h.leaving)
	}
}

func (h *hub) start() {
	h.tray.start(trayHooks{
		open:   h.showAll,
		toggle: h.toggle,
		add: func() {
			if uis := h.everyone(); len(uis) > 0 {
				uis[0].wantAdd.Store(true)
				uis[0].native.show()
				uis[0].ask()
			}
		},
		quit:    h.quit,
		options: func() (bool, bool) { s := h.settings(); return !s.AlertsOff, s.KeepAlive },
		flip: func(id int) {
			h.option(func(s *settings) {
				if id == menuAlerts {
					s.AlertsOff = !s.AlertsOff
				} else {
					s.KeepAlive = !s.KeepAlive
				}
			})
		},
	})
	go h.search()
	go h.lookOut()
}

// quit lets go of the cameras before the end, so the printers hear it.
func (h *hub) quit() {
	h.mu.Lock()
	h.leaving = true
	h.mu.Unlock()
	h.count()
	time.Sleep(150 * time.Millisecond)
	h.tray.stop()
	log.Print("closed")
	leave()
}

// stepAside explains, once, where a closed widget went.
func (h *hub) stepAside() {
	if h.settings().TrayTold {
		return
	}
	h.option(func(s *settings) { s.TrayTold = true })
	h.tray.notify(alert{title: "Porthole is still here", body: trayWords})
}
