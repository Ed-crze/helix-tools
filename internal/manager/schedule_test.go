package manager

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) Set(day, hour, min int) {
	c.mu.Lock()
	// December 2026: the 14th is a Monday.
	c.now = time.Date(2026, 12, day, hour, min, 0, 0, time.Local)
	c.mu.Unlock()
}

func scheduledManager(t *testing.T, e env, c *clock, shutdowns *atomic.Int32) *Manager {
	t.Helper()
	m, err := New(Config{BaseDir: e.base, StatePath: e.state, MaxActive: 3, Connections: 4, Now: c.Now,
		OnScheduleDone: func() { shutdowns.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Shutdown() })
	return m
}

func later(t *testing.T, m *Manager, url string) Task {
	t.Helper()
	ins, err := m.Inspect(context.Background(), url, AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := m.StartLater(ins.Token, "")
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func setSchedule(t *testing.T, m *Manager, s Schedule) {
	t.Helper()
	set := m.Settings()
	set.Schedule = s
	if _, err := m.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
}

func TestScheduleIsChecked(t *testing.T) {
	s, err := Schedule{Start: " 2:05", Days: []int{5, 1, 1}}.normalize()
	if err != nil || s.Start != "02:05" || s.Stop != "" || len(s.Days) != 2 || s.Days[0] != 1 {
		t.Fatalf("normalize = %+v, %v", s, err)
	}
	if s, _ := (Schedule{}).normalize(); s.Start != defaultStart {
		t.Fatalf("default start = %q", s.Start)
	}
	if s, _ := (Schedule{Days: []int{0, 1, 2, 3, 4, 5, 6}}).normalize(); s.Days != nil {
		t.Fatal("all seven days should mean every day")
	}
	for _, bad := range []Schedule{
		{Start: "25:00"}, {Start: "soon"}, {Start: "02:00", Stop: "02:00"}, {Days: []int{7}}, {WhenDone: "explode"},
	} {
		if _, err := bad.normalize(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestDownloadLaterWaitsForTheSchedule(t *testing.T) {
	data := testData(300 << 10)
	srv := server(data, 0)
	defer srv.Close()
	c := &clock{}
	c.Set(14, 1, 0)
	var shutdowns atomic.Int32
	m := scheduledManager(t, newEnv(t), c, &shutdowns)

	tk := later(t, m, srv.URL+"/a.m4a")
	if !tk.Later || tk.State != StateQueued {
		t.Fatalf("later task = %+v", tk)
	}
	time.Sleep(200 * time.Millisecond)
	if s := find(m, tk.ID); s.State != StateQueued || !s.Later {
		t.Fatalf("a later download started by itself: %s", s.State)
	}

	setSchedule(t, m, Schedule{Enabled: true, Start: "02:00", WhenDone: WhenDoneShutdown})
	c.Set(14, 1, 59)
	m.scheduleTick()
	if find(m, tk.ID).State != StateQueued {
		t.Fatal("started before its time")
	}
	c.Set(14, 2, 0)
	m.scheduleTick()
	waitFor(t, "scheduled download done", func() bool { return find(m, tk.ID).State == StateCompleted })
	if find(m, tk.ID).Later {
		t.Fatal("still marked later")
	}
	m.scheduleTick()
	m.scheduleTick()
	if shutdowns.Load() != 1 {
		t.Fatalf("shut down %d times, want once", shutdowns.Load())
	}

	// Already ran today: a new "later" download waits for tomorrow, or Start now.
	tk2 := later(t, m, srv.URL+"/b.m4a")
	c.Set(14, 3, 0)
	m.scheduleTick()
	if find(m, tk2.ID).State != StateQueued || !find(m, tk2.ID).Later {
		t.Fatal("ran twice in one day")
	}
	if n := m.StartScheduledNow(); n != 1 {
		t.Fatalf("Start now started %d", n)
	}
	waitFor(t, "started now", func() bool { return find(m, tk2.ID).State == StateCompleted })

	// "Start now" on one row (Resume) also takes it out of the later queue.
	tk3 := later(t, m, srv.URL+"/c.m4a")
	if err := m.Resume(tk3.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "row started now", func() bool { return find(m, tk3.ID).State == StateCompleted })
}

func TestScheduleStopsAndContinuesNextTime(t *testing.T) {
	data := testData(1 << 20)
	srv := server(data, 25*time.Millisecond)
	defer srv.Close()
	c := &clock{}
	var shutdowns atomic.Int32
	e := newEnv(t)
	m := scheduledManager(t, e, c, &shutdowns)
	setSchedule(t, m, Schedule{Enabled: true, Start: "23:00", Stop: "06:00", WhenDone: WhenDoneShutdown})

	tk := later(t, m, srv.URL+"/big.m4a")
	c.Set(14, 23, 0)
	m.scheduleTick()
	waitFor(t, "running", func() bool { return find(m, tk.ID).State == StateDownloading })

	c.Set(15, 5, 59) // overnight: still before the stop time
	m.scheduleTick()
	if find(m, tk.ID).State != StateDownloading {
		t.Fatal("stopped early")
	}
	c.Set(15, 6, 0)
	m.scheduleTick()
	waitFor(t, "stopped at 06:00", func() bool { s := find(m, tk.ID); return s.State == StatePaused && s.Later })
	if shutdowns.Load() != 0 {
		t.Fatal("shut down although the downloads were not finished")
	}

	// The 15th already ran (it started on the 14th, and the 15th at 23:00 is
	// a new day): next start continues where it stopped.
	c.Set(15, 23, 0)
	m.scheduleTick()
	waitFor(t, "continued and finished", func() bool { return find(m, tk.ID).State == StateCompleted })
	sameFile(t, find(m, tk.ID).Path(), data)
}

func TestScheduleDaysAndMissedStart(t *testing.T) {
	data := testData(64 << 10)
	srv := server(data, 0)
	defer srv.Close()
	c := &clock{}
	var shutdowns atomic.Int32
	m := scheduledManager(t, newEnv(t), c, &shutdowns)
	setSchedule(t, m, Schedule{Enabled: true, Start: "02:00", Stop: "06:00", Days: []int{1}}) // Mondays

	tk := later(t, m, srv.URL+"/a.m4a")
	c.Set(15, 3, 0) // Tuesday
	m.scheduleTick()
	if find(m, tk.ID).State != StateQueued {
		t.Fatal("ran on a day not chosen")
	}
	c.Set(21, 7, 0) // Monday, but after the stop time
	m.scheduleTick()
	if find(m, tk.ID).State != StateQueued {
		t.Fatal("ran after the stop time")
	}
	c.Set(28, 4, 30) // Monday; the computer was asleep at 02:00
	m.scheduleTick()
	waitFor(t, "caught up", func() bool { return find(m, tk.ID).State == StateCompleted })
	if shutdowns.Load() != 0 {
		t.Fatal("shut down without being asked to")
	}
}

func TestUserPauseDuringARunPreventsShutdown(t *testing.T) {
	data := testData(1 << 20)
	srv := server(data, 25*time.Millisecond)
	defer srv.Close()
	c := &clock{}
	var shutdowns atomic.Int32
	m := scheduledManager(t, newEnv(t), c, &shutdowns)
	setSchedule(t, m, Schedule{Enabled: true, Start: "02:00", WhenDone: WhenDoneShutdown})
	tk := later(t, m, srv.URL+"/a.m4a")
	c.Set(14, 2, 0)
	m.scheduleTick()
	waitFor(t, "running", func() bool { return find(m, tk.ID).State == StateDownloading })
	_ = m.Pause(tk.ID)
	waitFor(t, "paused", func() bool { return find(m, tk.ID).State == StatePaused })
	m.scheduleTick()
	m.scheduleTick()
	if shutdowns.Load() != 0 {
		t.Fatal("shut down while the user had paused a download")
	}
}

func TestSpeedLimits(t *testing.T) {
	data := testData(1 << 20)
	srv := server(data, 0)
	defer srv.Close()
	e := newEnv(t)
	m := e.manager(t, 3)
	set := m.Settings()
	set.SpeedLimit = 512 << 10
	if _, err := m.UpdateSettings(set); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	tk, err := m.Add(context.Background(), srv.URL+"/a.m4a", AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var seg string
	waitFor(t, "a picture of the parts", func() bool {
		s := find(m, tk.ID)
		if len(s.Segments) == segmentCells && strings.ContainsAny(s.Segments, "123456789") {
			seg = s.Segments
		}
		return seg != "" || s.State == StateCompleted
	})
	waitFor(t, "done", func() bool { return find(m, tk.ID).State == StateCompleted })
	if d := time.Since(start); d < 1300*time.Millisecond {
		t.Fatalf("1 MB at 512 KB/s took only %v", d)
	}
	if seg == "" {
		t.Fatal("no segment picture while downloading")
	}
	if find(m, tk.ID).Segments != "" {
		t.Fatal("a finished download still has a segment picture")
	}
	sameFile(t, find(m, tk.ID).Path(), data)

	// A download's own limit changes while it runs.
	set.SpeedLimit = 0
	_, _ = m.UpdateSettings(set)
	ins2, err := m.Inspect(context.Background(), srv.URL+"/b.m4a", AddOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tk2, _ := m.StartLater(ins2.Token, "")
	_ = m.SetSpeedLimit(tk2.ID, 64<<10) // ~16 s for 1 MB
	_ = m.Resume(tk2.ID)
	time.Sleep(600 * time.Millisecond)
	if s := find(m, tk2.ID); s.State == StateCompleted || s.SpeedLimit != 64<<10 {
		t.Fatalf("own limit not applied: %s %d", s.State, s.SpeedLimit)
	}
	_ = m.SetSpeedLimit(tk2.ID, 0)
	lifted := time.Now()
	waitFor(t, "done after lifting", func() bool { return find(m, tk2.ID).State == StateCompleted })
	if time.Since(lifted) > 5*time.Second {
		t.Fatal("lifting the limit did not speed it up")
	}
	if err := m.SetSpeedLimit("nope", 1); err != ErrNotFound {
		t.Fatalf("err = %v", err)
	}
	if err := m.Shutdown(); err != nil {
		t.Fatal(err)
	}

	// Settings and the later queue survive a restart.
	m2 := e.manager(t, 3)
	defer m2.Shutdown()
	set2 := m2.Settings()
	set2.Windows, set2.SpeedLimit = true, 2<<20
	set2.Schedule = Schedule{Enabled: true, Start: "01:30", Days: []int{6, 0}, WhenDone: WhenDoneShutdown}
	if _, err := m2.UpdateSettings(set2); err != nil {
		t.Fatal(err)
	}
	ins, _ := m2.Inspect(context.Background(), srv.URL+"/c.m4a", AddOptions{})
	lt, _ := m2.StartLater(ins.Token, "")
	_ = m2.Shutdown()
	m3 := e.manager(t, 3)
	defer m3.Shutdown()
	got := m3.Settings()
	if !got.Windows || got.SpeedLimit != 2<<20 || !got.Schedule.Enabled || got.Schedule.Start != "01:30" || len(got.Schedule.Days) != 2 || got.Schedule.WhenDone != WhenDoneShutdown {
		t.Fatalf("settings after restart = %+v", got)
	}
	if s := find(m3, lt.ID); !s.Later || s.State != StateQueued || m3.LaterCount() != 1 {
		t.Fatalf("later download after restart = %+v", s)
	}
}
