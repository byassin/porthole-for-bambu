package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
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
	phaseCode   // the printer says no to the code
)

// A picture older than this isn't live, whatever the connection claims.
const (
	videoFresh  = 3 * time.Second
	stillsFresh = 8 * time.Second // one or two a second at best, and Wi-Fi inside a printer
)

func (v view) fresh() time.Duration {
	if v.stills {
		return stillsFresh
	}
	return videoFresh
}

// engine follows one printer: it keeps the picture coming while anyone
// watches, listens to the print, and says what's wrong when it can't.
type engine struct {
	hub *hub

	mu     sync.Mutex
	t      target
	phase  phase
	tries  int
	pic    *picture
	picAt  time.Time
	job    job
	alarm  alarm
	eyes   int  // widgets that can be seen and show the camera
	wanted bool // the camera should be connected
	trial  func(error)

	ring              reel
	life              context.Context
	end               context.CancelFunc
	cancel, jobCancel context.CancelFunc
	wake, jobWake     chan struct{}
}

func (h *hub) newEngine(t target, trial func(error)) *engine {
	e := &engine{hub: h, t: t, phase: phaseOpening, trial: trial, wanted: trial != nil,
		wake: make(chan struct{}, 1), jobWake: make(chan struct{}, 1)}
	e.life, e.end = context.WithCancel(context.Background())
	if t.code == "" {
		e.phase = phaseCode
	}
	go e.run()
	go e.followJob()
	return e
}

type view struct {
	phase phase
	tries int
	pic   *picture
	picAt time.Time
	job   job
	t     target

	stills bool // the printer sends photos, not video
}

func (e *engine) view() view {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ring.drawn.Store(e.pic)
	return view{phase: e.phase, tries: e.tries, pic: e.pic, picAt: e.picAt, job: e.job, t: e.t, stills: e.ring.stills.Load()}
}

func (e *engine) target() target {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.t
}

func (e *engine) change(f func()) {
	e.mu.Lock()
	f()
	e.mu.Unlock()
	e.hub.redraw(e)
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// live takes a new picture. Call with the lock held.
func (e *engine) live(p *picture) {
	e.ring.latest.Store(p)
	e.pic, e.picAt, e.phase, e.tries = p, time.Now(), phaseLive, 0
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

func (e *engine) stop() {
	e.end()
	poke(e.wake)
	poke(e.jobWake)
}

// watchedBy is told how many widgets on screen show this camera. It is held
// only while someone looks, or, if asked, while printing.
func (e *engine) watchedBy(eyes int, keep bool) {
	e.mu.Lock()
	e.eyes = eyes
	e.ring.unseen.Store(eyes == 0)
	now := eyes > 0 || e.trial != nil || keep && e.job.printing() && time.Since(e.job.at) < 5*time.Minute
	turned := now != e.wanted
	e.wanted = now
	cancel := e.cancel
	e.mu.Unlock()
	if turned {
		if !now {
			log.Print("nobody watching, camera released")
		}
		if cancel != nil {
			cancel()
		}
		poke(e.wake)
	}
}

func (e *engine) run() {
	for e.life.Err() == nil {
		ctx, cancel := context.WithCancel(e.life)
		e.mu.Lock()
		e.cancel = cancel
		t, idle := e.t, !e.wanted
		e.mu.Unlock()
		if idle || t.code == "" {
			wait(e.wake, time.Hour)
		} else {
			e.look(ctx, t)
		}
		cancel()
	}
}

// watchSafely turns a crash inside the picture code into one more reconnect.
func (e *engine) watchSafely(ctx context.Context, t target, show func(*picture)) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("%v\n%s", p, debug.Stack())
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return watch(ctx, t.host, t.code, &e.ring, show)
}

func (e *engine) look(ctx context.Context, t target) {
	log.Printf("connecting to %s", t.host)
	if t.serial == "" { // typed address: learn who it is, to find it again if it moves
		if _, t.serial = bambuPort(ctx, t.host, "8883"); t.serial != "" {
			e.change(func() { e.t.serial = t.serial })
			e.hub.learnt(e, t)
			poke(e.jobWake)
		}
	}
	first := true
	err := e.watchSafely(ctx, t, func(p *picture) {
		if p == nil { // decoded, but nobody is looking
			e.mu.Lock()
			e.picAt = time.Now()
			e.mu.Unlock()
			return
		}
		var tell func(error)
		e.change(func() {
			e.live(p)
			tell, e.trial = e.trial, nil
		})
		if first {
			log.Printf("live, %dx%d", p.img.Rect.Dx(), p.img.Rect.Dy())
			first = false
			poke(e.jobWake) // the status feed may be waiting out a long pause
		}
		if tell != nil {
			tell(nil)
		}
	})
	if ctx.Err() != nil {
		return // our own doing
	}
	log.Print("stopped: ", t.hide(err))
	e.mu.Lock()
	tell := e.trial
	e.trial = nil
	e.mu.Unlock()
	if tell != nil { // a new printer that didn't work out
		tell(err)
		return
	}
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
				t.host = p.ip
				e.change(func() { e.t.host = p.ip })
				e.hub.learnt(e, t)
				poke(e.jobWake)
				return
			}
		}
	}
	wait(e.wake, pause)
}
