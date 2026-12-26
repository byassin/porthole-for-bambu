package main

import (
	"fmt"
	"strconv"
	"time"
)

const jobFresh = 45 * time.Second

func (j job) fresh(now time.Time) bool { return j.state != "" && now.Sub(j.at) <= jobFresh }

// word is the state in one or two words.
func (j job) word() string {
	switch j.state {
	case "PREPARE", "SLICING", "INIT":
		return "Getting ready"
	case "RUNNING":
		return "Printing"
	case "PAUSE":
		return "Paused"
	case "FINISH":
		return "Finished"
	case "FAILED":
		return "Stopped"
	}
	return "Ready"
}

// line says it all in a few words, or nothing when there is nothing to say.
func (j job) line(now time.Time) string {
	if !j.fresh(now) {
		return ""
	}
	pc := strconv.Itoa(j.percent) + "%"
	left := ""
	if j.minutes > 0 {
		left = "  ·  " + span(j.minutes) + " left"
	}
	switch j.state {
	case "PREPARE", "SLICING", "INIT":
		return "Getting ready"
	case "RUNNING":
		if j.percent == 0 && left == "" {
			return "Getting ready"
		}
		return pc + left
	case "PAUSE":
		return "Paused at " + pc + left
	case "FINISH":
		return "Print finished"
	case "FAILED":
		return "Print stopped at " + pc
	}
	return ""
}

func span(minutes int) string {
	h, m := minutes/60, minutes%60
	switch {
	case h == 0:
		return fmt.Sprintf("%d min", m)
	case m == 0:
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}

// age puts how old something is in words.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}
