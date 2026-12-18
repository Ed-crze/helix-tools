package torrent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"changeme/internal/tools"
	"changeme/internal/video"
)

// Backend runs torrents through one shared aria2, started the first time it
// is needed and stopped with Close.
type Backend struct {
	Tools   *tools.Manager
	DataDir string       // aria2's own files (its list of other computers); default next to the tools
	Client  *http.Client // fetches .torrent files from web links
	Exe     string       // aria2c to use; default: found through Tools

	mu sync.Mutex
	d  *daemon
}

// Progress is reported about twice a second.
type Progress struct {
	Downloaded int64
	Total      int64
	Speed      float64 // bytes per second
	ETA        time.Duration
	Peers      int // computers connected
	Seeds      int // of them, ones that have the whole torrent
}

// Job is one torrent to download.
type Job struct {
	Torrent []byte // the .torrent file
	Dir     string // where the file or folder goes
	Select  []int  // files to download (0-based); nil = all
	// Limit returns the current speed limit in bytes per second (0 = none);
	// it is read again while downloading, so changes apply at once.
	Limit func() int64
}

// ErrNoPeers means nobody sharing the torrent could be found in time.
var ErrNoPeers = errors.New("no one sharing this torrent could be found. Check your connection, or try again later")

func (b *Backend) exe() string {
	if b.Exe != "" {
		return b.Exe
	}
	if b.Tools == nil {
		return ""
	}
	p, _ := b.Tools.Path(tools.Aria2)
	return p
}

// Ready returns nil when aria2 is installed, or an ErrToolsMissing error so the
// interface offers the one-time setup.
func (b *Backend) Ready() error {
	if b.exe() == "" {
		return fmt.Errorf("%w (aria2 missing, needed for torrents)", video.ErrToolsMissing)
	}
	return nil
}

func (b *Backend) dataDir() string {
	if b.DataDir != "" {
		return b.DataDir
	}
	if b.Tools != nil {
		return filepath.Join(filepath.Dir(b.Tools.Dir()), "torrents")
	}
	return filepath.Join(os.TempDir(), "helix-torrents")
}

func (b *Backend) daemon() (*daemon, error) {
	if err := b.Ready(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.d != nil && b.d.alive() {
		return b.d, nil
	}
	d, err := startDaemon(b.exe(), b.dataDir())
	if err != nil {
		return nil, err
	}
	b.d = d
	return d, nil
}

// Close stops aria2. Unfinished torrents keep their files and can continue later.
func (b *Backend) Close() {
	b.mu.Lock()
	d := b.d
	b.d = nil
	b.mu.Unlock()
	d.stop()
}

// --------------------------------------------------------------- inspecting

// FetchTorrent gets the .torrent behind a link: a magnet link (asking other
// computers for it, which can take a little while), a web link to a .torrent
// file, or a .torrent file on this computer.
func (b *Backend) FetchTorrent(ctx context.Context, link string) ([]byte, *Meta, error) {
	var raw []byte
	var err error
	switch {
	case IsMagnet(link):
		raw, err = b.fetchMagnet(ctx, link)
	case strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://"):
		raw, err = b.fetchWeb(ctx, link, nil)
	default:
		raw, err = readLocal(link)
	}
	if err != nil {
		return nil, nil, err
	}
	m, err := ParseTorrent(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, m, nil
}

// FetchWeb downloads a .torrent file with extra headers (cookies from the browser).
func (b *Backend) FetchWeb(ctx context.Context, link string, hdr http.Header) ([]byte, *Meta, error) {
	raw, err := b.fetchWeb(ctx, link, hdr)
	if err != nil {
		return nil, nil, err
	}
	m, err := ParseTorrent(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, m, nil
}

func readLocal(p string) ([]byte, error) {
	st, err := os.Stat(p)
	if err != nil {
		return nil, errors.New("that .torrent file is no longer there")
	}
	if st.Size() > 32<<20 {
		return nil, ErrNotTorrent
	}
	return os.ReadFile(p)
}

func (b *Backend) fetchWeb(ctx context.Context, link string, hdr http.Header) ([]byte, error) {
	c := b.Client
	if c == nil {
		c = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the site answered %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

func (b *Backend) fetchMagnet(ctx context.Context, link string) ([]byte, error) {
	if _, err := ParseMagnet(link); err != nil {
		return nil, err
	}
	d, err := b.daemon()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(b.dataDir(), "meta-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var gid string
	err = d.call(ctx, "aria2.addUri", &gid, []string{link}, map[string]string{
		"dir": dir, "bt-metadata-only": "true", "bt-save-metadata": "true", "follow-torrent": "false",
	})
	if err != nil {
		return nil, explain(err)
	}
	defer d.forget(gid)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, ErrNoPeers
			}
			return nil, ctx.Err()
		case <-tick.C:
		}
		st, err := d.tellStatus(ctx, gid)
		if err != nil {
			return nil, explain(err)
		}
		switch st.Status {
		case "complete":
			found, _ := filepath.Glob(filepath.Join(dir, "*.torrent"))
			if len(found) == 0 {
				return nil, errors.New("the torrent's details arrived but could not be saved")
			}
			return os.ReadFile(found[0])
		case "error":
			return nil, statusError(st)
		case "removed":
			return nil, context.Canceled
		}
	}
}

// --------------------------------------------------------------- downloading

// Download runs one torrent until it is complete, fails, or ctx is cancelled.
// When cancelled, the files and aria2's progress file stay, so calling
// Download again with the same Job continues where it stopped.
func (b *Backend) Download(ctx context.Context, j Job, on func(Progress)) error {
	if on == nil {
		on = func(Progress) {}
	}
	limit := func() int64 { return 0 }
	if j.Limit != nil {
		limit = j.Limit
	}
	d, err := b.daemon()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(j.Dir, 0o755); err != nil {
		return err
	}
	opts := map[string]string{
		"dir": j.Dir, "seed-time": "0", "bt-remove-unselected-file": "true",
		"max-download-limit": strconv.FormatInt(limit(), 10),
	}
	if len(j.Select) > 0 {
		nums := make([]string, len(j.Select))
		for i, n := range j.Select {
			nums[i] = strconv.Itoa(n + 1) // aria2 counts from 1
		}
		opts["select-file"] = strings.Join(nums, ",")
	}
	var gid string
	if err := d.call(ctx, "aria2.addTorrent", &gid, base64.StdEncoding.EncodeToString(j.Torrent), []string{}, opts); err != nil {
		return explain(err)
	}
	defer d.forget(gid)

	applied := limit()
	type sample struct {
		at time.Time
		n  int64
	}
	var hist []sample
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		if !d.alive() {
			return errors.New("aria2 stopped unexpectedly; press Resume to continue")
		}
		st, err := d.tellStatus(ctx, gid)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return explain(err)
		}
		if l := limit(); l != applied {
			if d.call(ctx, "aria2.changeOption", nil, gid, map[string]string{"max-download-limit": strconv.FormatInt(l, 10)}) == nil {
				applied = l
			}
		}
		p := Progress{
			Downloaded: int64(st.CompletedLength), Total: int64(st.TotalLength),
			Speed: float64(st.DownloadSpeed), Peers: int(st.Connections), Seeds: int(st.NumSeeders),
		}
		now := time.Now()
		hist = append(hist, sample{now, p.Downloaded})
		if len(hist) > 10 {
			hist = hist[len(hist)-10:]
		}
		if dt := now.Sub(hist[0].at).Seconds(); dt > 1 { // smoother than aria2's instant speed
			if avg := float64(p.Downloaded-hist[0].n) / dt; avg > 0 && p.Total > 0 {
				p.ETA = time.Duration(float64(p.Total-p.Downloaded) / avg * float64(time.Second))
			}
		}
		switch st.Status {
		case "complete":
			p.Downloaded = p.Total
			on(p)
			return nil
		case "error":
			return statusError(st)
		case "removed":
			return errors.New("the torrent was stopped")
		}
		on(p)
	}
}

// statusError turns aria2's error code into a plain sentence.
func statusError(st *status) error {
	switch st.ErrorCode {
	case "9":
		return errors.New("the disk is full")
	case "12", "13":
		return errors.New("a file with the same name is already there")
	case "15", "16", "17", "18":
		return errors.New("Helix Tools could not write the file. Check the folder and that the disk has space")
	case "26":
		return ErrNotTorrent
	}
	if st.ErrorMessage != "" {
		return fmt.Errorf("aria2: %s", st.ErrorMessage)
	}
	return fmt.Errorf("the torrent failed (aria2 error %s)", st.ErrorCode)
}

func explain(err error) error {
	var re *rpcError
	if errors.As(err, &re) {
		low := strings.ToLower(re.Message)
		switch {
		case strings.Contains(low, "already registered"):
			return errors.New("this torrent is already downloading")
		case strings.Contains(low, "bencode") || strings.Contains(low, "torrent"):
			return fmt.Errorf("%w (%s)", ErrNotTorrent, re.Message)
		}
	}
	return err
}
