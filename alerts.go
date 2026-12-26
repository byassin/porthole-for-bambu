package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

// Bambu Lab's own error texts, as collected by the ha-bambulab project (MIT).
//
//go:embed assets/errors.txt.gz
var errorTexts []byte

var errorTable = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	z, err := gzip.NewReader(bytes.NewReader(errorTexts))
	if err != nil {
		log.Print("error texts: ", err)
		return m
	}
	for sc := bufio.NewScanner(z); sc.Scan(); {
		if code, text, ok := strings.Cut(sc.Text(), "\t"); ok {
			m[code] = text
		}
	}
	return m
})

type alert struct {
	title, body string
	warn        bool
}

const cancelled = "0300400C" // "The task was canceled."

// alarm turns two reports in a row into the alerts worth sending.
type alarm struct{ told map[string]time.Time }

func (a *alarm) news(old, now job) (out []alert) {
	if old.state == "" {
		// Just started: what's already on the printer's screen isn't news.
		a.told = map[string]time.Time{}
		for _, p := range now.problems {
			a.told[p] = now.at
		}
		return nil
	}
	var trouble []string
	for _, p := range now.problems {
		seen, ok := a.told[p]
		a.told[p] = now.at // still showing; a flicker is not a new problem
		if ok && now.at.Sub(seen) < 10*time.Minute || slices.Contains(old.problems, p) || p == cancelled || p == "0C0003000003000B" {
			continue
		}
		if t := errorTable()[p]; t != "" {
			trouble = append(trouble, t)
		} else {
			log.Printf("printer code %s has no text, not alerting", p)
		}
	}
	if old.printing() && now.state != old.state {
		switch now.state {
		case "FINISH":
			out = append(out, alert{title: "Print finished", body: now.name})
		case "FAILED":
			title := "Print failed"
			if slices.Contains(now.problems, cancelled) {
				title = "Print cancelled"
			}
			out = append(out, alert{title: fmt.Sprintf("%s at %d%%", title, now.percent), body: now.name, warn: true})
		case "PAUSE":
			out = append(out, alert{title: fmt.Sprintf("Print paused at %d%%", now.percent), body: now.name, warn: true})
		}
	}
	if len(trouble) > 0 {
		body := strings.Join(trouble, "\n")
		if len(out) > 0 {
			out[0].body = strings.TrimSpace(body + "\n" + out[0].body)
		} else {
			out = append(out, alert{title: "The printer reports a problem", body: body, warn: true})
		}
	}
	return out
}
