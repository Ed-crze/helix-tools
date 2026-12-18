package manager

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Schedule starts the "Download later" queue at a time of day, like IDM's
// scheduler, and can stop it again and shut the computer down when it is done.
type Schedule struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`    // "HH:MM", local time
	Stop     string `json:"stop"`     // "HH:MM", or "" to run until everything is done
	Days     []int  `json:"days"`     // 0 = Sunday … 6 = Saturday; empty = every day
	WhenDone string `json:"whenDone"` // "" (nothing) or "shutdown"
}

// WhenDoneShutdown shuts the computer down once a scheduled run has finished.
const WhenDoneShutdown = "shutdown"

const defaultStart = "02:00"

func (s Schedule) clone() Schedule {
	s.Days = slices.Clone(s.Days)
	return s
}

func parseClock(v string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("%q is not a time like 02:30", v)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// normalize checks a schedule and fills in defaults.
func (s Schedule) normalize() (Schedule, error) {
	s = s.clone()
	if strings.TrimSpace(s.Start) == "" {
		s.Start = defaultStart
	}
	start, err := parseClock(s.Start)
	if err != nil {
		return Schedule{}, fmt.Errorf("start time: %w", err)
	}
	s.Start = fmt.Sprintf("%02d:%02d", start/60, start%60)
	if strings.TrimSpace(s.Stop) != "" {
		stop, err := parseClock(s.Stop)
		if err != nil {
			return Schedule{}, fmt.Errorf("stop time: %w", err)
		}
		if stop == start {
			return Schedule{}, fmt.Errorf("the stop time is the same as the start time")
		}
		s.Stop = fmt.Sprintf("%02d:%02d", stop/60, stop%60)
	} else {
		s.Stop = ""
	}
	days := s.Days[:0]
	for _, d := range s.Days {
		if d < 0 || d > 6 {
			return Schedule{}, fmt.Errorf("day %d does not exist", d)
		}
		if !slices.Contains(days, d) {
			days = append(days, d)
		}
	}
	slices.Sort(days)
	if len(days) == 7 {
		days = nil // every day
	}
	s.Days = days
	switch s.WhenDone {
	case "", WhenDoneShutdown:
	default:
		return Schedule{}, fmt.Errorf("unknown action %q", s.WhenDone)
	}
	return s, nil
}

func (s Schedule) onDay(t time.Time) bool {
	return len(s.Days) == 0 || slices.Contains(s.Days, int(t.Weekday()))
}

// schedRun is the scheduler's memory: the day it last ran and the run in
// progress, if any.
type schedRun struct {
	ranOn  string              // "2006-01-02"
	ids    map[string]struct{} // downloads this run started
	stopAt time.Time           // zero: no stop time
}

func (m *Manager) scheduleLoop() {
	defer m.saverWG.Done()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	m.scheduleTick()
	for {
		select {
		case <-tick.C:
			m.scheduleTick()
		case <-m.quit:
			return
		}
	}
}

// scheduleTick starts or stops the scheduled queue when it is time, and
// notices when a run has finished.
func (m *Manager) scheduleTick() {
	now := m.cfg.Now()
	var snaps []Task
	var done bool

	m.mu.Lock()
	s := m.cfg.Schedule
	today := now.Format("2006-01-02")
	mins := now.Hour()*60 + now.Minute()

	if m.sched.ids != nil {
		switch {
		case !m.sched.stopAt.IsZero() && !now.Before(m.sched.stopAt):
			snaps = m.stopRunLocked()
		case m.runFinishedLocked():
			done = s.WhenDone == WhenDoneShutdown && m.runCompletedLocked()
			m.sched = schedRun{ranOn: m.sched.ranOn}
		}
	} else if s.Enabled && s.onDay(now) && m.sched.ranOn != today {
		start, _ := parseClock(s.Start)
		stop := -1
		if s.Stop != "" {
			stop, _ = parseClock(s.Stop)
		}
		// Start at the start time, or later the same day if the computer was
		// off or asleep then, as long as the stop time has not passed.
		inWindow := mins >= start && (stop < 0 || stop < start || mins < stop)
		if inWindow {
			m.sched.ranOn = today
			snaps = m.startRunLocked(now)
		}
	}
	m.mu.Unlock()

	for _, t := range snaps {
		m.changed(t)
	}
	if len(snaps) > 0 {
		_ = m.save()
	}
	if done && m.cfg.OnScheduleDone != nil {
		m.cfg.OnScheduleDone()
	}
}

// StartScheduledNow starts the "Download later" queue at once. It counts as a
// scheduled run: the stop time and "when done" still apply.
func (m *Manager) StartScheduledNow() int {
	m.mu.Lock()
	snaps := m.startRunLocked(m.cfg.Now())
	m.mu.Unlock()
	for _, t := range snaps {
		m.changed(t)
	}
	_ = m.save()
	return len(snaps)
}

// LaterCount is how many downloads are waiting for the scheduler.
func (m *Manager) LaterCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, t := range m.tasks {
		if t.Later {
			n++
		}
	}
	return n
}

func (m *Manager) startRunLocked(now time.Time) []Task {
	var snaps []Task
	ids := map[string]struct{}{}
	if m.sched.ids != nil { // already running: add to it
		ids = m.sched.ids
	}
	for _, id := range m.order {
		t := m.tasks[id]
		if !t.Later {
			continue
		}
		t.Later = false
		if t.State == StatePaused || t.State == StateQueued {
			t.State = StateQueued
		}
		ids[id] = struct{}{}
	}
	if len(ids) == 0 {
		return nil
	}
	m.sched.ids = ids
	m.sched.stopAt = time.Time{}
	if s := m.cfg.Schedule; s.Enabled && s.Stop != "" {
		stop, _ := parseClock(s.Stop)
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		at := day.Add(time.Duration(stop) * time.Minute)
		if !at.After(now) { // an overnight run stops tomorrow
			at = at.AddDate(0, 0, 1)
		}
		m.sched.stopAt = at
	}
	m.scheduleLocked()
	for id := range ids {
		snaps = append(snaps, view(m.tasks[id]))
	}
	return snaps
}

// stopRunLocked pauses what the run has not finished and puts it back in the
// "Download later" queue for the next time.
func (m *Manager) stopRunLocked() []Task {
	var snaps []Task
	for id := range m.sched.ids {
		t := m.tasks[id]
		if t == nil {
			continue
		}
		switch t.State {
		case StateDownloading:
			if r := m.runs[id]; r != nil {
				r.why = whyPause
				r.cancel()
			}
			t.Later = true
		case StateQueued, StatePaused:
			t.State, t.Later = StatePaused, true
		default:
			continue
		}
		snaps = append(snaps, view(t))
	}
	m.sched = schedRun{ranOn: m.sched.ranOn}
	return snaps
}

// runFinishedLocked: nothing of the run is waiting or downloading any more
// (paused downloads count as the user stopping the run).
func (m *Manager) runFinishedLocked() bool {
	for id := range m.sched.ids {
		t := m.tasks[id]
		if t == nil {
			continue
		}
		if t.State == StateQueued || t.State == StateDownloading {
			return false
		}
	}
	return true
}

// runCompletedLocked: the run ended by itself, with at least one download
// finished and none paused by the user, so shutting down loses nothing.
func (m *Manager) runCompletedLocked() bool {
	finished := false
	for id := range m.sched.ids {
		t := m.tasks[id]
		switch {
		case t == nil:
		case t.State == StatePaused:
			return false
		case t.State == StateCompleted:
			finished = true
		}
	}
	return finished
}
