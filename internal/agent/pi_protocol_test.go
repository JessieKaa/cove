package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPiProtocolStateAndCommandSource(t *testing.T) {
	state, err := decodePiState(json.RawMessage(`{"model":{"id":"id","name":"name","provider":"p"},"thinkingLevel":"high","isStreaming":true,"isCompacting":true,"autoCompactionEnabled":true,"steeringMode":"all","followUpMode":"one","sessionId":"s","sessionName":"n","messageCount":4,"pendingMessageCount":2}`))
	if err != nil || state.ModelID != "id" || state.Provider != "p" || !state.AutoCompaction || !state.IsStreaming || !state.IsCompacting || state.PendingMessageCount != 2 || state.SessionID != "s" {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	var command SlashCommand
	if err := json.Unmarshal([]byte(`{"name":"skill:test","source":"skill","sourceInfo":{"path":"/a","source":"local","scope":"project","origin":"package","baseDir":"/b"}}`), &command); err != nil || command.SourceInfo.BaseDir != "/b" || command.Source != "skill" {
		t.Fatalf("command=%+v err=%v", command, err)
	}
}

func TestPiExtensionUIEventsNoResponse(t *testing.T) {
	for _, tc := range []struct{ raw, method, text, key string }{
		{`{"method":"notify","message":"hello","notifyType":"warning"}`, "notify", "", ""},
		{`{"method":"setStatus","statusKey":"k","statusText":"working"}`, "setStatus", "working", "k"},
		{`{"method":"setWidget","widgetKey":"w","widgetLines":["a","b"]}`, "setWidget", "", "w"},
		{`{"method":"setTitle","title":"title"}`, "setTitle", "", ""},
		{`{"method":"set_editor_text","text":"draft"}`, "set_editor_text", "draft", ""},
	} {
		var output strings.Builder
		var got Event
		handlePiDialog(context.Background(), &output, []byte(tc.raw), func(e Event) { got = e })
		if output.Len() != 0 || got.Kind != EventExtensionUI || got.ExtensionUI == nil || got.ExtensionUI.Method != tc.method || got.ExtensionUI.Text != tc.text || got.ExtensionUI.StatusKey != tc.key {
			t.Fatalf("%s: %+v output=%q", tc.method, got, output.String())
		}
	}
}
