package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"changeme/internal/bridge"
)

func TestWriteExtension(t *testing.T) {
	for _, target := range extensionTargets {
		dir := filepath.Join(t.TempDir(), target)
		if err := writeExtension(dir, target); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s manifest: %v", target, err)
		}
		bg := m["background"].(map[string]any)
		_, worker := bg["service_worker"]
		_, scripts := bg["scripts"]
		if (target == "chrome") != worker || (target == "firefox") != scripts {
			t.Fatalf("%s got the wrong manifest: %v", target, bg)
		}
		for _, f := range []string{"background.js", "content.js", "popup.html", "popup.js", "popup.css", "icons/icon128.png"} {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
				t.Errorf("%s: %s missing", target, f)
			}
		}
		left, _ := filepath.Glob(filepath.Join(dir, "manifest.*.json"))
		if len(left) > 0 {
			t.Errorf("%s: stray %v", target, left)
		}
		// Writing again over an existing copy works (updates).
		if err := writeExtension(dir, target); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBrowserOffersKeepTheBrowserDetails(t *testing.T) {
	var b browserOffers
	b.remember(bridge.Offer{URL: "https://cdn.example.com/a.zip", Cookies: "s=1", Referrer: "https://example.com/", FileName: "a.zip"})
	h, name, ok := b.lookup("https://cdn.example.com/a.zip")
	if !ok || h.Get("Cookie") != "s=1" || h.Get("Referer") != "https://example.com/" || name != "a.zip" {
		t.Fatalf("lookup = %v %q %v", h, name, ok)
	}
	h.Set("Cookie", "changed")
	if h2, _, _ := b.lookup("https://cdn.example.com/a.zip"); h2.Get("Cookie") != "s=1" {
		t.Fatal("the stored header can be changed from outside")
	}
	if _, _, ok := b.lookup("https://cdn.example.com/other.zip"); ok {
		t.Fatal("found a link that was never sent")
	}
}
