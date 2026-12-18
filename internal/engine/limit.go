package engine

import (
	"context"
	"sync"
	"time"
)

// Limiter caps download speed. One limiter can be shared by many downloads
// (the overall limit) and each download can have its own as well; a download
// waits for all of them. The rate can change while downloads run. The zero
// value and nil are both "no limit".
type Limiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second; 0 = unlimited
	tokens float64
	last   time.Time
}

// NewLimiter returns a limiter of bps bytes per second (0 = no limit).
func NewLimiter(bps int64) *Limiter {
	l := &Limiter{}
	l.SetRate(bps)
	return l
}

// SetRate changes the limit; 0 or less removes it.
func (l *Limiter) SetRate(bps int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rate = max(float64(bps), 0)
	l.tokens = 0
	l.last = time.Now()
}

// Rate is the current limit in bytes per second (0 = none).
func (l *Limiter) Rate() int64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return int64(l.rate)
}

// Wait takes n bytes from the allowance, sleeping when the download is ahead
// of the limit. It returns early with ctx's error.
func (l *Limiter) Wait(ctx context.Context, n int) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	if l.rate <= 0 {
		l.mu.Unlock()
		return nil
	}
	now := time.Now()
	burst := max(l.rate/4, 16<<10) // a quarter second of data keeps it smooth
	l.tokens = min(l.tokens+now.Sub(l.last).Seconds()*l.rate, burst)
	l.last = now
	l.tokens -= float64(n) // may go below zero: that debt is the wait
	debt := -l.tokens
	rate := l.rate
	l.mu.Unlock()
	if debt <= 0 {
		return nil
	}
	wait := time.Duration(debt / rate * float64(time.Second))
	// Sleep in short steps, so lifting or raising the limit takes effect at once.
	for wait > 0 {
		step := min(wait, 200*time.Millisecond)
		if err := sleep(ctx, step); err != nil {
			return err
		}
		wait -= step
		if r := l.Rate(); r == 0 || float64(r) > rate*1.5 {
			l.mu.Lock()
			l.tokens = max(l.tokens, 0)
			l.mu.Unlock()
			return nil
		}
	}
	return nil
}

func waitAll(ctx context.Context, ls []*Limiter, n int) error {
	for _, l := range ls {
		if err := l.Wait(ctx, n); err != nil {
			return err
		}
	}
	return nil
}
