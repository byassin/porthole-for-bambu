package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

type phase int

const (
	phaseNone    phase = iota // no printer yet
	phaseOpening              // connecting for the first time
	phaseLive
	phaseLost   // had a picture, or the printer said something odd
	phaseSwitch // LAN Only Liveview is off
	phaseAway   // printer off or gone from the network
	phaseBusy   // it answers, but another viewer seems to have the camera
	phaseCode   // the printer says no to the saved code
)

// A picture older than this isn't live, whatever the connection claims.
const picFresh = 3 * time.Second

// engine finds the printer, keeps the picture coming and says what's wrong when it can't.
type engine struct {
	mu       sync.Mutex
	set      settings // set.cur is the saved printer; only a working switch replaces it
	phase    phase
	tries    int
	pic      *picture
	picAt    time.Time
	job      job
	alarm    alarm
	tray     tray
	hidden   bool    // nobody can see the window
	wanted   bool    // the camera should be connected
	choosing bool    // the Change printer screen is open
	trial    *target // a new printer being tried, not saved yet
	failed   error   // why the last trial didn't work
	found    []printer
	scanned  bool

	cancel, jobCancel       context.CancelFunc
	wake, jobWake, scanWake chan struct{}
	redraw                  func()
}

func newEngine(redraw func()) *engine {
	e := &engine{set: loadSettings(), redraw: redraw,
		wake: make(chan struct{}, 1), jobWake: make(chan struct{}, 1), scanWake: make(chan struct{}, 1)}
	if e.set.cur.host != "" {
		e.phase = phaseOpening
		if e.set.cur.code == "" {
			e.phase = phaseCode
		}
	}
	return e
}

func (e *engine) start() {
	e.wanted = true
	go e.run()
	go e.followJob()
	go e.search()
}

type view struct {
	phase    phase
	tries    int
	pic      *picture
	picAt    time.Time
	job      job
	set      settings
	setup    bool // show the setup screen
	choosing bool // ...with a saved printer to go back to
	trying   bool
	failed   error
	scanned  bool
	list     []choice
}

type choice struct {
	target
	current, known bool
}

func (e *engine) view() view {
	e.mu.Lock()
	defer e.mu.Unlock()
	drawn.Store(e.pic)
	v := view{phase: e.phase, tries: e.tries, pic: e.pic, picAt: e.picAt, job: e.job, set: e.set,
		choosing: e.choosing, trying: e.trial != nil, failed: e.failed, scanned: e.scanned}
	v.setup = e.choosing || e.phase == phaseNone || e.phase == phaseCode
	if v.setup {
		add := func(t target) {
			if !slices.ContainsFunc(v.list, func(c choice) bool { return c.same(t) }) {
				_, known := e.set.known(t)
				v.list = append(v.list, choice{t, t.same(e.set.cur), known})
			}
		}
		if e.set.cur.host != "" {
			add(e.set.cur)
		}
		if e.phase != phaseCode || e.choosing {
			for _, p := range e.found {
				add(target{host: p.ip, serial: p.serial})
			}
		}
	}
	return v
}

func (e *engine) change(f func()) {
	e.mu.Lock()
	f()
	e.mu.Unlock()
	e.redraw()
}

// live takes a new picture. Call with the lock held.
func (e *engine) live(p *picture) {
	latest.Store(p)
	e.pic, e.picAt, e.phase, e.tries = p, time.Now(), phaseLive, 0
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// nudge drops the current connections and lets the loops look at things afresh.
func (e *engine) nudge() {
	e.mu.Lock()
	if e.cancel != nil {
		e.cancel()
	}
	if e.jobCancel != nil {
		e.jobCancel()
	}
	e.mu.Unlock()
	poke(e.wake)
	poke(e.jobWake)
}

// choose opens the printer screen. The saved printer stays saved, and its
// picture keeps running behind.
func (e *engine) choose() {
	e.change(func() { e.choosing, e.failed, e.found, e.scanned = true, nil, nil, false })
	poke(e.scanWake)
}

// back closes that screen and changes nothing.
func (e *engine) back() {
	e.mu.Lock()
	trying := e.trial != nil
	e.choosing, e.trial, e.failed = false, nil, nil
	e.mu.Unlock()
	if trying {
		e.nudge()
	}
	e.redraw()
}

// use tries a printer. An empty code means the one saved for it.
func (e *engine) use(t target) {
	e.mu.Lock()
	if k, ok := e.set.known(t); ok {
		if t.serial == "" {
			t.serial = k.serial
		}
		if t.code == "" {
			t.code = k.code
		}
		if e.choosing && k.code == t.code && t.same(e.set.cur) && t.host == e.set.cur.host {
			e.mu.Unlock()
			e.back() // that's the one already showing
			return
		}
	}
	e.failed = nil
	if e.set.cur.host == "" { // nothing saved that could be lost
		e.set.switchTo(t)
		e.phase, e.tries = phaseOpening, 0
		e.set.save()
	} else {
		e.trial = &t
	}
	e.mu.Unlock()
	e.nudge()
	e.redraw()
}

// want: the camera is held only while someone looks, or, if asked, while printing.
// Call with the lock held.
func (e *engine) want() bool {
	return e.trial != nil || !e.hidden ||
		e.set.KeepAlive && e.job.printing() && time.Since(e.job.at) < 5*time.Minute
}

// glance is told twice a second whether the window can be seen.
func (e *engine) glance(hidden bool) {
	e.mu.Lock()
	e.hidden = hidden
	unseen.Store(hidden)
	now := e.want()
	turned := now != e.wanted
	e.wanted = now
	cancel := e.cancel
	e.mu.Unlock()
	if turned {
		if !now {
			log.Print("hidden, camera released")
		}
		if cancel != nil {
			cancel()
		}
		poke(e.wake)
	}
}

func (e *engine) option(f func(*settings)) {
	e.change(func() {
		f(&e.set)
		e.set.save()
	})
}

// keep saves the window's place if it changed.
func (e *engine) keep(place []int, max bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if slices.Equal(place, e.set.Place) && max == e.set.Max {
		return
	}
	e.set.Place, e.set.Max = place, max
	e.set.save()
}

func (e *engine) busyWithPrinter() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.set.cur.host != ""
}

func (e *engine) knows(t target) (target, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.set.known(t)
}

// search looks for printers while the setup screen needs them.
func (e *engine) search() {
	for {
		e.mu.Lock()
		looking := e.choosing || e.phase == phaseNone
		var skip string
		if e.set.cur.host != "" {
			skip = e.set.cur.host // on the list anyway; leave its camera in peace
		}
		e.mu.Unlock()
		if !looking {
			wait(e.scanWake, time.Hour)
			continue
		}
		hosts := slices.DeleteFunc(localHosts(), func(h string) bool { return h == skip })
		list := scan(context.Background(), hosts)
		e.change(func() {
			e.scanned = true
			if len(list) > 0 {
				e.found = list
			}
		})
		if len(list) > 0 {
			wait(e.scanWake, time.Hour) // found, leave the network alone
		} else {
			wait(e.scanWake, 5*time.Second)
		}
	}
}

func (e *engine) run() {
	for {
		ctx, cancel := context.WithCancel(context.Background())
		e.mu.Lock()
		e.cancel = cancel
		t, trial, idle := e.set.cur, e.trial, !e.want()
		e.mu.Unlock()
		switch {
		case trial != nil:
			e.try(ctx, trial)
		case idle || t.host == "" || t.code == "":
			wait(e.wake, time.Hour)
		default:
			e.look(ctx, t)
		}
		cancel()
	}
}

// watchSafely turns a crash inside the picture code into one more reconnect.
func watchSafely(ctx context.Context, t target, show func(*picture)) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%v\n%s", p, debug.Stack())
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return watch(ctx, t.host, t.code, show)
}

// try opens a new printer. Only its first picture makes it the saved one.
func (e *engine) try(ctx context.Context, t *target) {
	log.Printf("trying %s", t.host)
	if t.serial == "" {
		_, t.serial = bambuPort(ctx, t.host, "8883")
	}
	won := false
	err := watchSafely(ctx, *t, func(p *picture) {
		if p == nil {
			return
		}
		e.change(func() {
			if !won {
				if e.trial != t {
					return // cancelled meanwhile
				}
				won = true
				log.Printf("switched to %s, %dx%d", t.host, p.img.Rect.Dx(), p.img.Rect.Dy())
				if !e.set.cur.same(*t) {
					e.job = job{}
				}
				e.set.switchTo(*t)
				e.trial, e.choosing, e.failed = nil, false, nil
				e.set.save()
				if e.jobCancel != nil {
					e.jobCancel()
				}
				poke(e.jobWake)
			}
			e.live(p)
		})
	})
	if ctx.Err() != nil {
		return
	}
	log.Print("stopped: ", t.hide(err))
	e.change(func() {
		if won {
			e.phase = phaseLost
		} else if e.trial == t {
			e.trial, e.failed = nil, err // the saved printer takes over again
		}
	})
}

func (e *engine) look(ctx context.Context, t target) {
	log.Printf("connecting to %s", t.host)
	if t.serial == "" { // typed address: learn who it is, to find it again if it moves
		if _, t.serial = bambuPort(ctx, t.host, "8883"); t.serial != "" {
			e.change(func() {
				if e.set.cur.host == t.host {
					e.set.cur.serial = t.serial
					e.set.save()
				}
			})
			poke(e.jobWake)
		}
	}
	first := true
	err := watchSafely(ctx, t, func(p *picture) {
		if p == nil { // decoded, but nobody is looking
			e.mu.Lock()
			e.picAt = time.Now()
			e.mu.Unlock()
			return
		}
		if first {
			log.Printf("live, %dx%d", p.img.Rect.Dx(), p.img.Rect.Dy())
			first = false
			poke(e.jobWake) // the status feed may be waiting out a long pause
		}
		e.change(func() { e.live(p) })
	})
	if ctx.Err() != nil {
		return // our own doing
	}
	log.Print("stopped: ", t.hide(err))
	var pause time.Duration
	e.change(func() {
		e.tries++
		switch {
		case errors.Is(err, errCode):
			// Ask for the code again, but keep the saved one and keep trying it
			// now and then, in case the printer was only starting up.
			e.phase, pause = phaseCode, 30*time.Second
		case errors.Is(err, errSwitch):
			e.phase, pause = phaseSwitch, 3*time.Second
		case errors.Is(err, errAway):
			e.phase, pause = phaseAway, 5*time.Second
		default:
			switch {
			case errors.Is(err, errBusy) && e.tries > 1:
				e.phase = phaseBusy
			case e.phase != phaseOpening && e.phase != phaseBusy:
				e.phase = phaseLost
			}
			pause = min(time.Duration(1<<min(e.tries, 4))*time.Second/2, 8*time.Second)
		}
	})
	// The router may have given the printer a new address: look for its serial number.
	if errors.Is(err, errAway) && t.serial != "" {
		for _, p := range findPrinters(ctx) {
			if p.serial == t.serial && p.ip != t.host && ctx.Err() == nil {
				log.Printf("printer moved to %s", p.ip)
				e.change(func() {
					if e.set.cur.same(t) {
						e.set.cur.host = p.ip
						e.set.save()
					}
				})
				poke(e.jobWake)
				return
			}
		}
	}
	wait(e.wake, pause)
}
