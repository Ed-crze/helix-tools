package main

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"changeme/internal/shell"
)

// The browser extension travels inside the program and is written out when
// the user wants to add it to a browser.
//
//go:embed all:extension
var extensionFiles embed.FS

// ExtensionSetup tells the interface where the extension was written.
type ExtensionSetup struct {
	Chrome  string `json:"chrome"`  // folder for Chrome, Edge, Brave, Opera and Vivaldi ("Load unpacked")
	Firefox string `json:"firefox"` // folder for Firefox (its manifest.json is what Firefox asks for)
	Seen    bool   `json:"seen"`    // an extension has talked to the app since it started
}

var extensionTargets = []string{"chrome", "firefox"}

func (s *DownloadService) extensionDir() string {
	return filepath.Join(filepath.Dir(s.tools.Dir()), "browser-extension")
}

// PrepareBrowserExtension writes the extension (both browser versions) into
// the app's folder, replacing older copies, and says where it is.
func (s *DownloadService) PrepareBrowserExtension() (ExtensionSetup, error) {
	base := s.extensionDir()
	for _, target := range extensionTargets {
		if err := writeExtension(filepath.Join(base, target), target); err != nil {
			return ExtensionSetup{}, err
		}
	}
	return ExtensionSetup{
		Chrome:  filepath.Join(base, "chrome"),
		Firefox: filepath.Join(base, "firefox"),
		Seen:    s.bridge != nil && s.bridge.Seen(),
	}, nil
}

// ShowExtensionFolder opens the extension's folder for "chrome" or "firefox".
func (s *DownloadService) ShowExtensionFolder(browser string) error {
	if browser != "chrome" && browser != "firefox" {
		return errors.New("unknown browser")
	}
	dir := filepath.Join(s.extensionDir(), browser)
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		if _, err := s.PrepareBrowserExtension(); err != nil {
			return err
		}
	}
	if browser == "firefox" { // Firefox asks for the manifest file itself
		return shell.Reveal(filepath.Join(dir, "manifest.json"))
	}
	return shell.Open(dir)
}

// writeExtension copies the shared files and the target's manifest into dir.
func writeExtension(dir, target string) error {
	return fs.WalkDir(extensionFiles, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := p[len("extension"):]
		out := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		// manifest.json is Chrome's (so the source folder itself can be loaded
		// with "Load unpacked"); Firefox gets manifest.firefox.json instead.
		switch name := path.Base(p); {
		case name == "manifest.json" && target != "chrome":
			return nil
		case name == "manifest.firefox.json":
			if target != "firefox" {
				return nil
			}
			out = filepath.Join(dir, "manifest.json")
		}
		data, err := extensionFiles.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
}
