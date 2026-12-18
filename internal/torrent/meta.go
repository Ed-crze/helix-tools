// Package torrent downloads torrents and magnet links with aria2, a small,
// well-tested download program that runs in the background and is controlled
// over a local connection only Helix Tools knows the password to.
//
// This file reads .torrent files and magnet links (no aria2 needed).
package torrent

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
)

// File is one file inside a torrent.
type File struct {
	Path string `json:"path"` // inside the torrent, with "/" between folders
	Size int64  `json:"size"`
}

// Meta is what a .torrent file says.
type Meta struct {
	Name     string // the file name (single-file torrent) or folder name
	InfoHash string // 40 hex characters: the torrent's identity
	Files    []File // in the torrent's own order (aria2 numbers them from 1)
	Total    int64
	Single   bool // one file, saved directly (not in a folder)
	Private  bool
	Trackers []string
}

var (
	ErrNotTorrent = errors.New("that is not a valid .torrent file")
	ErrBadMagnet  = errors.New("that magnet link has no torrent ID (btih) in it")
)

// ParseTorrent reads a .torrent file.
func ParseTorrent(raw []byte) (*Meta, error) {
	d := &decoder{b: raw}
	v, err := d.value()
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotTorrent, err)
	}
	top, ok := v.(map[string]any)
	if !ok || d.infoStart < 0 {
		return nil, ErrNotTorrent
	}
	info, ok := top["info"].(map[string]any)
	if !ok {
		return nil, ErrNotTorrent
	}
	sum := sha1.Sum(raw[d.infoStart:d.infoEnd])
	m := &Meta{InfoHash: hex.EncodeToString(sum[:])}
	m.Name = safeName(str(info["name.utf-8"], str(info["name"], "")))
	if m.Name == "" {
		m.Name = m.InfoHash
	}
	if p, _ := info["private"].(int64); p == 1 {
		m.Private = true
	}
	if files, ok := info["files"].([]any); ok {
		for _, f := range files {
			fd, ok := f.(map[string]any)
			if !ok {
				return nil, ErrNotTorrent
			}
			size, _ := fd["length"].(int64)
			parts, _ := fd["path.utf-8"].([]any)
			if len(parts) == 0 {
				parts, _ = fd["path"].([]any)
			}
			var segs []string
			for _, p := range parts {
				if s := safeName(str(p, "")); s != "" {
					segs = append(segs, s)
				}
			}
			if len(segs) == 0 || size < 0 {
				return nil, ErrNotTorrent
			}
			m.Files = append(m.Files, File{Path: strings.Join(segs, "/"), Size: size})
			m.Total += size
		}
	} else {
		size, ok := info["length"].(int64)
		if !ok || size < 0 {
			return nil, ErrNotTorrent
		}
		m.Single = true
		m.Files = []File{{Path: m.Name, Size: size}}
		m.Total = size
	}
	if len(m.Files) == 0 {
		return nil, ErrNotTorrent
	}
	if a := str(top["announce"], ""); a != "" {
		m.Trackers = append(m.Trackers, a)
	}
	if tiers, ok := top["announce-list"].([]any); ok {
		for _, tier := range tiers {
			list, _ := tier.([]any)
			for _, t := range list {
				if s := str(t, ""); s != "" && !contains(m.Trackers, s) {
					m.Trackers = append(m.Trackers, s)
				}
			}
		}
	}
	return m, nil
}

// Magnet is what a magnet link says.
type Magnet struct {
	InfoHash string // 40 hex characters
	Name     string // "dn": a display name, if the link has one
	Trackers []string
}

// ParseMagnet reads a magnet link.
func ParseMagnet(link string) (*Magnet, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || !strings.EqualFold(u.Scheme, "magnet") {
		return nil, ErrBadMagnet
	}
	q := u.Query()
	mg := &Magnet{Name: safeName(q.Get("dn")), Trackers: q["tr"]}
	for _, xt := range q["xt"] {
		h, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		switch len(h) {
		case 40:
			if _, err := hex.DecodeString(h); err == nil {
				mg.InfoHash = h
			}
		case 32:
			if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(h)); err == nil {
				mg.InfoHash = hex.EncodeToString(b)
			}
		}
	}
	if mg.InfoHash == "" {
		return nil, ErrBadMagnet
	}
	return mg, nil
}

// IsMagnet reports whether s is a magnet link.
func IsMagnet(s string) bool {
	return len(s) > 8 && strings.EqualFold(s[:7], "magnet:")
}

// Largest is the biggest of the chosen files (all files when none are chosen).
func (m *Meta) Largest(chosen []int) File {
	best := File{}
	for i, f := range m.Files {
		if (len(chosen) == 0 || contains(chosen, i)) && f.Size >= best.Size {
			best = f
		}
	}
	return best
}

// Size is the total size of the chosen files (all when none are chosen).
func (m *Meta) Size(chosen []int) int64 {
	if len(chosen) == 0 {
		return m.Total
	}
	var n int64
	for _, i := range chosen {
		if i >= 0 && i < len(m.Files) {
			n += m.Files[i].Size
		}
	}
	return n
}

// ParseSelection reads a file choice like "files:0,2,5" (0-based). "" or a
// choice of every file means all of them (nil).
func ParseSelection(s string, count int) ([]int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	list, ok := strings.CutPrefix(s, "files:")
	if !ok {
		return nil, fmt.Errorf("unknown file choice %q", s)
	}
	seen := map[int]bool{}
	var out []int
	for _, p := range strings.Split(list, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 || n >= count {
			return nil, fmt.Errorf("the torrent has no file number %q", p)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("choose at least one file")
	}
	sort.Ints(out)
	if len(out) == count {
		return nil, nil
	}
	return out, nil
}

// safeName keeps a torrent's names from escaping its folder or using
// characters Windows does not allow.
func safeName(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\\", "/"))
	s = path.Base("/" + s)
	if s == "/" || s == "." || s == ".." {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, s)
	return strings.TrimRight(s, ". ")
}

func str(v any, def string) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return def
}

func contains[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- bencode

type decoder struct {
	b         []byte
	i         int
	depth     int
	infoStart int // where the top-level "info" dictionary begins and ends,
	infoEnd   int // to compute the torrent's ID from its exact bytes
}

func (d *decoder) value() (any, error) {
	if d.depth == 0 {
		d.infoStart, d.infoEnd = -1, -1
	}
	if d.i >= len(d.b) {
		return nil, errors.New("unexpected end")
	}
	if d.depth > 64 {
		return nil, errors.New("nested too deeply")
	}
	switch c := d.b[d.i]; {
	case c == 'i':
		end := indexFrom(d.b, 'e', d.i)
		if end < 0 {
			return nil, errors.New("bad integer")
		}
		n, err := strconv.ParseInt(string(d.b[d.i+1:end]), 10, 64)
		if err != nil {
			return nil, err
		}
		d.i = end + 1
		return n, nil
	case c >= '0' && c <= '9':
		colon := indexFrom(d.b, ':', d.i)
		if colon < 0 {
			return nil, errors.New("bad string")
		}
		n, err := strconv.Atoi(string(d.b[d.i:colon]))
		if err != nil || n < 0 || colon+1+n > len(d.b) {
			return nil, errors.New("bad string length")
		}
		s := d.b[colon+1 : colon+1+n]
		d.i = colon + 1 + n
		return s, nil
	case c == 'l':
		d.i++
		d.depth++
		var out []any
		for d.i < len(d.b) && d.b[d.i] != 'e' {
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		if d.i >= len(d.b) {
			return nil, errors.New("unterminated list")
		}
		d.i++
		d.depth--
		return out, nil
	case c == 'd':
		d.i++
		d.depth++
		out := map[string]any{}
		for d.i < len(d.b) && d.b[d.i] != 'e' {
			k, err := d.value()
			if err != nil {
				return nil, err
			}
			key, ok := k.([]byte)
			if !ok {
				return nil, errors.New("dictionary key is not a string")
			}
			start := d.i
			v, err := d.value()
			if err != nil {
				return nil, err
			}
			if d.depth == 1 && string(key) == "info" {
				d.infoStart, d.infoEnd = start, d.i
			}
			out[string(key)] = v
		}
		if d.i >= len(d.b) {
			return nil, errors.New("unterminated dictionary")
		}
		d.i++
		d.depth--
		return out, nil
	}
	return nil, fmt.Errorf("unexpected byte %q", d.b[d.i])
}

func indexFrom(b []byte, c byte, from int) int {
	for i := from; i < len(b) && i < from+32; i++ {
		if b[i] == c {
			return i
		}
	}
	return -1
}
