package config

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestChatWheelScaleClamp(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   float64
		want float64
	}{
		{"default-on-zero", 0, DefaultChatWheelScale},
		{"negative", -1, DefaultChatWheelScale},
		{"nan", math.NaN(), DefaultChatWheelScale},
		{"inf", math.Inf(1), DefaultChatWheelScale},
		{"min-clamp", 0.01, MinChatWheelScale},
		{"max-clamp", 9, MaxChatWheelScale},
		{"valid", 1.5, 1.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClampChatWheelScale(tc.in); got != tc.want {
				t.Fatalf("ClampChatWheelScale(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestChatWheelScalePreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	if err := os.WriteFile(path, []byte(`{"onboarded":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.ChatWheelScale != DefaultChatWheelScale {
		t.Fatalf("legacy preference = %v, want %v", legacy.ChatWheelScale, DefaultChatWheelScale)
	}
	for _, scale := range []float64{0.5, 1, 2, 3} {
		if err := Save(path, Preferences{ChatWheelScale: scale}); err != nil {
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
		if _, ok := raw["chat_wheel_scale"]; !ok {
			t.Fatalf("missing chat_wheel_scale in %s", data)
		}
		got, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if got.ChatWheelScale != scale {
			t.Fatalf("round trip: got %v want %v", got.ChatWheelScale, scale)
		}
	}
}
