// Package engine is Helix Tools' IDM-style download core.
//
// How it works:
//  1. Probe   - ask the server for the file size and whether it supports
//     HTTP Range requests (resumable / segmentable downloads).
//  2. Split   - cut the file into many small chunks.
//  3. Fetch   - N workers (connections) pull chunks from a shared queue, so a
//     fast connection simply takes more chunks. Nothing sits idle.
//  4. Write   - every worker writes straight into its own offset of a
//     pre-allocated ".part" file, then the file is renamed.
//
// Servers without Range support fall back to a single stream.
package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultConnections = 8
	maxConnections     = 32 // IDM's own upper limit
	defaultRetries     = 5
	minChunk           = 512 * 1024
	maxChunk           = 8 * 1024 * 1024
	bufSize            = 128 * 1024
	defaultUserAgent   = "HelixTools/0.1"
)

// Progress is delivered to Options.OnProgress about 4 times a second.
// The callback is always called from a single goroutine.
type Progress struct {
	Downloaded int64         // bytes written so far
	Total      int64         // -1 when the server did not say
	Speed      float64       // bytes per second, smoothed over ~3s
	ETA        time.Duration // 0 when unknown
}

// Options controls a download. The zero value is usable.
type Options struct {
	Connections int         // parallel connections (default 8, max 32)
	Retries     int         // retries per chunk (default 5)
	Header      http.Header // extra headers: Referer, Cookie, User-Agent...
	Client      *http.Client
	Resume      *ResumeState // optional: lets a download continue after pause/restart
	Limits      []*Limiter   // speed limits to respect (overall and this download's); nil entries are ignored
	OnProgress  func(Progress)
}

// Info describes a remote file.
type Info struct {
	URL          string
	FinalURL     string // after redirects
	Size         int64  // -1 if unknown
	Ranges       bool   // server supports Range requests
	FileName     string
	ContentType  string
	ETag         string
	LastModified string
	Attachment   bool // server explicitly marks it as a download (Content-Disposition: attachment)
}

// ---------------------------------------------------------------- options

func (o Options) withDefaults() Options {
	if o.Connections <= 0 {
		o.Connections = defaultConnections
	}
	if o.Connections > maxConnections {
		o.Connections = maxConnections
	}
	if o.Retries <= 0 {
		o.Retries = defaultRetries
	}
	if o.Client == nil {
		o.Client = NewClient(o.Connections)
	}
	return o
}

// NewClient builds an HTTP client tuned for parallel downloads. Share one
// client between downloads so connections can be reused.
func NewClient(conns int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = conns * 2
	tr.ResponseHeaderTimeout = 30 * time.Second
	// HTTP/2 multiplexes every request over ONE TCP connection, which defeats
	// the point of parallel segments (servers throttle per connection).
	// Turning it off takes THREE settings, and missing any one breaks every
	// https:// site that offers HTTP/2:
	//   - ForceAttemptHTTP2 / TLSNextProto: stop Go from speaking HTTP/2
	//   - NextProtos: stop the TLS handshake from ADVERTISING h2. Cloning the
	//     default transport copies "h2" into here, and if it stays the server
	//     picks HTTP/2 while we then talk HTTP/1.1 ("malformed HTTP response").
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	tr.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	return &http.Client{Transport: tr}
}

func newRequest(ctx context.Context, url string, hdr http.Header) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", defaultUserAgent)
	}
	return req, nil
}

// ------------------------------------------------------------------ probe

// Probe finds out the size, name and Range support of a URL. It sends a GET
// for "bytes=0-0" instead of HEAD because many servers answer HEAD wrongly.
func Probe(ctx context.Context, rawURL string, o Options) (*Info, error) {
	o = o.withDefaults()
	req, err := newRequest(ctx, rawURL, o.Header)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err := o.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("probe: %w", err)
	}
	defer resp.Body.Close() // not drained on purpose: closing a 200 aborts the transfer

	info := &Info{
		URL:          rawURL,
		FinalURL:     resp.Request.URL.String(),
		ContentType:  resp.Header.Get("Content-Type"),
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		FileName:     fileNameFor(resp),
		Attachment:   strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Disposition"))), "attachment"),
	}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if total, ok := contentRangeTotal(resp.Header.Get("Content-Range")); ok {
			info.Size, info.Ranges = total, true
		} else {
			info.Size = -1
		}
	case http.StatusOK:
		info.Size = resp.ContentLength // may be -1
	case http.StatusRequestedRangeNotSatisfiable:
		info.Size = 0 // empty file
	default:
		return nil, fmt.Errorf("probe: server returned %s", resp.Status)
	}
	return info, nil
}

// contentRangeTotal parses "bytes 0-0/12345" and returns 12345.
func contentRangeTotal(h string) (int64, bool) {
	i := strings.LastIndex(h, "/")
	if i < 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(h[i+1:]), 10, 64)
	if err != nil || n < 0 {
		return 0, false // "*" means unknown
	}
	return n, true
}

func fileNameFor(resp *http.Response) string {
	name := ""
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			name = params["filename"]
		}
	}
	if name == "" {
		name = path.Base(resp.Request.URL.Path)
	}
	return SafeFileName(name)
}

// SafeFileName strips path parts and characters Windows does not allow.
func SafeFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" || name == "." || name == "/" {
		return "download"
	}
	return name
}

// --------------------------------------------------------------- download

// Download fetches info.FinalURL into dest. Data goes to dest+".part" and is
// renamed on success; on failure or cancel the .part file is kept so the
// download can continue later when the same ResumeState is passed again.
func Download(ctx context.Context, info *Info, dest string, o Options) error {
	o = o.withDefaults()
	part := dest + ".part"

	resuming := false
	if o.Resume != nil && info.Ranges && info.Size > 0 {
		if st, err := os.Stat(part); err == nil && st.Size() == info.Size {
			resuming = o.Resume.compatible(info.Size)
		}
	}
	flags := os.O_CREATE | os.O_RDWR
	if !resuming {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}

	t := &tracker{total: info.Size, cb: o.OnProgress}
	if resuming {
		t.add(o.Resume.doneBytes(info.Size))
	}
	stop := t.start()

	if info.Ranges && info.Size > 0 {
		err = downloadSegmented(ctx, info, f, o, t, resuming)
	} else {
		if o.Resume != nil {
			o.Resume.Reset() // a single stream cannot be resumed
		}
		err = downloadSingle(ctx, info, f, o, t)
	}

	stop()
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(part, dest)
}

// ResumeState remembers which chunks are finished. Save it (it marshals to
// JSON) and pass it back to Download to continue where you left off. It is
// safe to Snapshot while a download is running.
type ResumeState struct {
	mu        sync.Mutex
	ChunkSize int64         `json:"chunkSize"`
	Done      []bool        `json:"done"`
	partial   map[int]int64 // bytes of unfinished chunks received in this session
}

func NewResume() *ResumeState { return &ResumeState{} }

// Reset forgets all progress.
func (r *ResumeState) Reset() { r.reset(0, 0) }

func (r *ResumeState) reset(chunk int64, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ChunkSize = chunk
	r.Done = make([]bool, n)
}

// Snapshot returns an independent copy that is safe to marshal.
func (r *ResumeState) Snapshot() *ResumeState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &ResumeState{ChunkSize: r.ChunkSize, Done: append([]bool(nil), r.Done...)}
}

// Chunks reports how many chunks are finished out of the total.
func (r *ResumeState) Chunks() (done, total int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.Done {
		if d {
			done++
		}
	}
	return done, len(r.Done)
}

func (r *ResumeState) compatible(size int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ChunkSize <= 0 {
		return false
	}
	return int64(len(r.Done)) == (size+r.ChunkSize-1)/r.ChunkSize
}

func (r *ResumeState) chunkSize() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ChunkSize
}

func (r *ResumeState) isDone(i int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Done[i]
}

func (r *ResumeState) markDone(i int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Done[i] = true
	delete(r.partial, i)
}

func (r *ResumeState) clearPartial() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.partial = nil
}

func (r *ResumeState) addPartial(i int, n int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.partial == nil {
		r.partial = map[int]int64{}
	}
	r.partial[i] += n
}

// Map draws the download as buckets characters, '0' (nothing yet) to '9'
// (complete), each covering an equal slice of the file: the picture of the
// connections at work that IDM shows. "" when nothing is known yet.
func (r *ResumeState) Map(size int64, buckets int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ChunkSize <= 0 || size <= 0 || buckets <= 0 || len(r.Done) == 0 {
		return ""
	}
	have := func(a, b int64) int64 { // bytes we have in [a, b)
		var sum int64
		for i := a / r.ChunkSize; i*r.ChunkSize < b && int(i) < len(r.Done); i++ {
			cs := i * r.ChunkSize
			ce := min(cs+r.ChunkSize, size)
			got := ce // end of what we have in this chunk
			if !r.Done[i] {
				got = cs + r.partial[int(i)]
			}
			lo, hi := max(cs, a), min(got, b)
			if hi > lo {
				sum += hi - lo
			}
		}
		return sum
	}
	out := make([]byte, buckets)
	for k := range buckets {
		a := size * int64(k) / int64(buckets)
		b := size * int64(k+1) / int64(buckets)
		frac := 1.0
		if b > a {
			frac = float64(have(a, b)) / float64(b-a)
		}
		out[k] = '0' + byte(frac*9+0.0001)
	}
	return string(out)
}

func (r *ResumeState) numChunks() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.Done)
}

func (r *ResumeState) doneBytes(size int64) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum int64
	for i, d := range r.Done {
		if d {
			sum += min(r.ChunkSize, size-int64(i)*r.ChunkSize)
		}
	}
	return sum
}

func chunkSizeFor(size int64, conns int) int64 {
	c := size / int64(conns*4)
	return min(max(c, minChunk), maxChunk)
}

func downloadSegmented(parent context.Context, info *Info, f *os.File, o Options, t *tracker, resuming bool) error {
	rs := o.Resume
	if rs == nil {
		rs = NewResume()
	}
	if !resuming {
		if err := f.Truncate(info.Size); err != nil { // pre-allocate
			return err
		}
		chunk := chunkSizeFor(info.Size, o.Connections)
		rs.reset(chunk, int((info.Size+chunk-1)/chunk))
	}
	chunk := rs.chunkSize()
	rs.clearPartial() // unfinished chunks start again from their beginning

	var pending []int // chunks that still need downloading
	for i, n := 0, rs.numChunks(); i < n; i++ {
		if !rs.isDone(i) {
			pending = append(pending, i)
		}
	}
	workers := min(o.Connections, len(pending))

	jobs := make(chan int, len(pending))
	for _, i := range pending {
		jobs <- i
	}
	close(jobs)

	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	fail := func(err error) {
		once.Do(func() { firstErr = err; cancel() })
	}

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, bufSize)
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				start := int64(i) * chunk
				end := min(start+chunk, info.Size) - 1
				mark := func(n int64) { rs.addPartial(i, n) }
				if err := fetchRange(ctx, info, f, start, end, buf, o, t, mark); err != nil {
					fail(err)
					return
				}
				rs.markDone(i)
			}
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return firstErr
	}
	return parent.Err() // non-nil if the caller cancelled
}

// fetchRange downloads bytes [start,end] and retries on transient errors,
// resuming from the last byte it managed to write.
func fetchRange(ctx context.Context, info *Info, f *os.File, start, end int64, buf []byte, o Options, t *tracker, mark func(int64)) error {
	pos := start
	var last error
	for attempt := 0; attempt <= o.Retries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, backoff(attempt)); err != nil {
				return err
			}
		}
		n, err := fetchOnce(ctx, info, f, pos, end, buf, o, t, mark)
		pos += n
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var p permanent
		if errors.As(err, &p) {
			return err
		}
		last = err
	}
	return fmt.Errorf("bytes %d-%d failed after %d retries: %w", start, end, o.Retries, last)
}

// fetchOnce makes one request. It returns how many bytes it wrote.
func fetchOnce(ctx context.Context, info *Info, f *os.File, start, end int64, buf []byte, o Options, t *tracker, mark func(int64)) (int64, error) {
	req, err := newRequest(ctx, info.FinalURL, o.Header)
	if err != nil {
		return 0, permanent{err}
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	// If-Range makes the server send the WHOLE file (200) if it changed
	// since the probe, instead of silently mixing two versions together.
	if info.ETag != "" && !strings.HasPrefix(info.ETag, "W/") {
		req.Header.Set("If-Range", info.ETag)
	}
	resp, err := o.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusPartialContent:
	case resp.StatusCode == http.StatusOK:
		return 0, permanent{errors.New("server ignored the Range header or the file changed during download")}
	default:
		return 0, statusError(resp)
	}

	body := io.LimitReader(resp.Body, end-start+1)
	pos := start
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.WriteAt(buf[:n], pos); werr != nil {
				return pos - start, permanent{werr} // disk error: retrying will not help
			}
			pos += int64(n)
			t.add(int64(n))
			mark(int64(n))
			if err := waitAll(ctx, o.Limits, n); err != nil {
				return pos - start, err
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return pos - start, rerr
		}
	}
	if pos != end+1 {
		return pos - start, io.ErrUnexpectedEOF
	}
	return pos - start, nil
}

// downloadSingle is the fallback for servers without Range support.
func downloadSingle(ctx context.Context, info *Info, f *os.File, o Options, t *tracker) error {
	req, err := newRequest(ctx, info.FinalURL, o.Header)
	if err != nil {
		return err
	}
	resp, err := o.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	buf := make([]byte, bufSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			t.add(int64(n))
			if err := waitAll(ctx, o.Limits, n); err != nil {
				return err
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// ----------------------------------------------------------------- errors

// permanent marks errors that retrying cannot fix (404, disk full, ...).
type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

func statusError(resp *http.Response) error {
	err := fmt.Errorf("server returned %s", resp.Status)
	if resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode >= 500 {
		return err // transient: worth retrying
	}
	return permanent{err}
}

func backoff(attempt int) time.Duration {
	d := 500 * time.Millisecond << (attempt - 1)
	return min(d, 8*time.Second)
}

func sleep(ctx context.Context, d time.Duration) error {
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-tm.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// --------------------------------------------------------------- progress

type tracker struct {
	total int64
	done  atomic.Int64
	cb    func(Progress)
}

func (t *tracker) add(n int64) { t.done.Add(n) }

// start launches the reporting goroutine and returns a function that stops
// it after one last update (so the UI always sees the final number).
func (t *tracker) start() (stop func()) {
	if t.cb == nil {
		return func() {}
	}
	quit := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		type sample struct {
			at time.Time
			n  int64
		}
		samples := []sample{{time.Now(), t.done.Load()}}
		emit := func() {
			now, cur := time.Now(), t.done.Load()
			samples = append(samples, sample{now, cur})
			if len(samples) > 12 { // ~3 seconds of history
				samples = samples[len(samples)-12:]
			}
			first := samples[0]
			var speed float64
			if dt := now.Sub(first.at).Seconds(); dt > 0 {
				speed = float64(cur-first.n) / dt
			}
			var eta time.Duration
			if t.total > 0 && speed > 0 {
				eta = time.Duration(float64(t.total-cur) / speed * float64(time.Second))
			}
			t.cb(Progress{Downloaded: cur, Total: t.total, Speed: speed, ETA: eta})
		}
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				emit()
			case <-quit:
				emit()
				return
			}
		}
	}()
	return func() { close(quit); <-finished }
}
