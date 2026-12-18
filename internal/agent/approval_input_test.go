package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestACPApprovalPreservesInputAndDigest(t *testing.T) {
	raw := json.RawMessage(`{"path":"a.txt","content":"hello","other":{"z":1,"a":2}}`)
	p := acpPermissionParams{ToolCall: acpPermissionToolCall{Name: "write", RawInput: raw}}
	ev := buildACPApprovalEvent("id", "test", p, "/work")
	if string(ev.ToolInput) != string(raw) || ev.InputUnparsed || ev.InputDigest == "" {
		t.Fatalf("lost input: %+v", ev)
	}
	same, err := ApprovalInputDigest(json.RawMessage(`{"other":{"a":2,"z":1},"content":"hello","path":"a.txt"}`))
	if err != nil || same != ev.InputDigest {
		t.Fatalf("canonical digest mismatch %s %v", same, err)
	}
	p.ToolCall.Args = json.RawMessage(`{"path":"different"}`)
	if !buildACPApprovalEvent("id", "test", p, "").InputUnparsed {
		t.Fatal("conflicting inputs accepted")
	}
	p.ToolCall.Args = nil
	p.ToolCall.RawInput = json.RawMessage(`{"path":`)
	if ev := buildACPApprovalEvent("id", "test", p, ""); !ev.InputUnparsed || !strings.Contains(string(ev.ToolInput), "path") {
		t.Fatal("malformed input not preserved and marked")
	}
}
