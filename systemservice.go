package main

import (
	"errors"
	"os"

	"changeme/internal/system"
)

// LaunchLinks returns, once, the links Helix Tools was started with (a magnet
// link or .torrent file opened from Windows or macOS). The interface asks for
// them when it has loaded; links that arrive later are sent as "links:open".
func (s *DownloadService) LaunchLinks() []string {
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	out := s.launch
	s.launch = nil
	s.launchTaken = true
	if out == nil {
		out = []string{}
	}
	return out
}

// openLinks hands links the system asked Helix Tools to open to the
// interface: kept for LaunchLinks until it has loaded, sent at once after.
func (s *DownloadService) openLinks(links []string) {
	if len(links) == 0 {
		return
	}
	s.launchMu.Lock()
	if !s.launchTaken || s.app == nil {
		s.launch = append(s.launch, links...)
		s.launchMu.Unlock()
		return
	}
	s.launchMu.Unlock()
	s.app.Event.Emit("links:open", links)
}

func exePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", errors.New("could not find where Helix Tools is installed")
	}
	return exe, nil
}

// SystemStatus says whether Helix Tools starts with Windows (or at login on a
// Mac) and opens
// magnet links and .torrent files.
func (s *DownloadService) SystemStatus() system.Status {
	exe, err := exePath()
	if err != nil {
		return system.Status{}
	}
	return system.Get(exe)
}

// SetStartWithWindows turns starting with Windows on or off.
func (s *DownloadService) SetStartWithWindows(on bool) (system.Status, error) {
	exe, err := exePath()
	if err != nil {
		return system.Status{}, err
	}
	if err := system.SetStartWithWindows(exe, on); err != nil {
		return system.Get(exe), err
	}
	return system.Get(exe), nil
}

// SetOpensTorrents makes magnet links and .torrent files open in Helix Tools, or stops it.
func (s *DownloadService) SetOpensTorrents(on bool) (system.Status, error) {
	exe, err := exePath()
	if err != nil {
		return system.Status{}, err
	}
	if err := system.SetOpensTorrents(exe, on); err != nil {
		return system.Get(exe), err
	}
	return system.Get(exe), nil
}
