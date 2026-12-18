package agent

import "testing"

func TestValidateHookPayload(t *testing.T) {
	cases := []struct {
		name, body, wait string
		valid            bool
	}{
		{"valid approval", `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"echo ok","n":12345678901234567890},"command":"echo ok"}`, "1", true},
		{"valid stop", `{"event":"Stop"}`, "", true},
		{"notification", `{"hook_event_name":"Notification"}`, "", true},
		{"malformed", `{`, "", false},
		{"trailing", `{"event":"Stop"} {}`, "", false},
		{"missing event", `{}`, "", false},
		{"unknown event", `{"event":"Other"}`, "", false},
		{"conflicting event", `{"event":"Stop","hook_event_name":"Notification"}`, "", false},
		{"stop wait", `{"event":"Stop"}`, "1", false},
		{"missing tool", `{"event":"PreToolUse","tool_input":{}}`, "1", false},
		{"missing input", `{"event":"PreToolUse","tool_name":"Bash"}`, "1", false},
		{"array input", `{"event":"PreToolUse","tool_name":"Bash","tool_input":[]}`, "1", false},
		{"null input", `{"event":"PreToolUse","tool_name":"Bash","tool_input":null}`, "1", false},
		{"conflicting command", `{"event":"PreToolUse","tool_name":"Bash","command":"safe","tool_input":{"command":"different"}}`, "1", false},
		{"nonstring command", `{"event":"PreToolUse","tool_name":"Bash","tool_input":{"command":5}}`, "1", false},
		{"duplicate event", `{"event":"Stop","event":"Notification"}`, "", false},
		{"duplicate nested", `{"event":"PreToolUse","tool_name":"Bash","tool_input":{"command":"a","command":"b"}}`, "1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := validateHookPayload([]byte(tc.body), tc.wait)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
			if tc.valid && got.event == "PreToolUse" {
				want, err := ApprovalInputDigest(got.payload.ToolInput)
				if err != nil || got.inputDigest != want || got.command != "echo ok" {
					t.Fatal("approval input was not preserved and bound")
				}
			}
		})
	}
}
