package coveui

import (
	"fmt"
	"testing"
	"time"
)

func TestWindowActivityPolicy(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	if app.ensureWindowActivity() != nil {
		t.Fatal("headless app registered a window")
	}
	var absent *windowActivity
	if !absent.visible() || absent.interval(time.Second) != time.Second {
		t.Fatal("headless policy must remain active")
	}
	s := &windowActivity{}
	s.focused.Store(true)
	if !s.visible() || s.interval(30*time.Second) != 30*time.Second {
		t.Fatal("focused policy")
	}
	s.focused.Store(false)
	if s.interval(30*time.Second) != 120*time.Second {
		t.Fatal("blur should reduce polling")
	}
	s.minimized.Store(true)
	if s.visible() {
		t.Fatal("minimized window is not visible")
	}
	s.hidden.Store(true)
	s.minimized.Store(false)
	if s.visible() {
		t.Fatal("restoring a hidden window must not make it visible")
	}
	s.hidden.Store(false)
	if !s.visible() {
		t.Fatal("shown and restored window should be visible")
	}
}

func TestImageCacheEntryLimitsBothCaches(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	for _, cache := range []*imageCache{&app.imageCache, &app.remoteImageCache} {
		for i := 0; i < imageCacheEntries; i++ {
			cache.get(fmt.Sprint(i))
		}
		cache.get("0")
		cache.get("new")
		if len(cache.entries) != 128 || cache.entries["1"] != nil || cache.entries["0"] == nil {
			t.Fatal("cache did not enforce 128-entry LRU")
		}
	}
	if imageCacheBytes != 16<<20 {
		t.Fatal("unexpected image byte budget")
	}
}
