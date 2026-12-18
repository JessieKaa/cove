package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSmoothScrollingPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"onboarded":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.SmoothScrolling != nil || !legacy.SmoothScrollOn() {
		t.Fatal("legacy preference should default on")
	}
	for _, on := range []bool{false, true} {
		if err := Save(path, Preferences{SmoothScrolling: &on}); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatal(err)
		}
		if string(raw["smooth_scrolling"]) != map[bool]string{true: "true", false: "false"}[on] {
			t.Fatalf("wrong JSON: %s", data)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.SmoothScrolling == nil || got.SmoothScrollOn() != on {
			t.Fatalf("round trip: %+v", got.SmoothScrolling)
		}
	}
}
