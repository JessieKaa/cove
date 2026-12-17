package config

import (
	"encoding/json"
	"testing"
)

func TestTUIPreferenceJSON(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		on       bool
		explicit bool
	}{
		{`{}`, true, false}, {`{"tui_enabled":true}`, true, true}, {`{"tui_enabled":false}`, false, true},
	} {
		var p Preferences
		if err := json.Unmarshal([]byte(tc.raw), &p); err != nil {
			t.Fatal(err)
		}
		if p.TUIOn() != tc.on || (p.TUIEnabled != nil) != tc.explicit {
			t.Fatalf("%s: %+v", tc.raw, p.TUIEnabled)
		}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var round Preferences
		if err := json.Unmarshal(data, &round); err != nil {
			t.Fatal(err)
		}
		if round.TUIOn() != tc.on || (round.TUIEnabled != nil) != tc.explicit {
			t.Fatalf("round trip %s", data)
		}
	}
}
