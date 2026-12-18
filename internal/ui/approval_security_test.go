package coveui

import (
	"encoding/json"
	"strings"
	"testing"

	"cove/internal/agent"
	"cove/internal/bots"
	"github.com/egoist/mygo/ui"
)

func TestBotControlOperatorsDoNotGrantPermission(t *testing.T) {
	for _, op := range []string{"&", "&&", "||", ";", "|", "\n", ">", "<", "`", "$()", "${}", "*", "-option", "%", "^"} {
		t.Run(op, func(t *testing.T) {
			command := "cove bot list " + op
			auditBotApproval("shell", command, false)
			mode := bots.ParsePermissionMode(agent.ProviderClaude, "")
			if botAutoAllows("", agent.ProviderClaude, mode) {
				t.Fatalf("command %q granted approval", command)
			}
		})
	}
}

func TestApprovalIntegrityAndTruncation(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"path": "/tmp/a", "content": strings.Repeat("x", approvalInputPreviewLimit+1), "unknown": "value"})
	digest, err := agent.ApprovalInputDigest(raw)
	if err != nil {
		t.Fatal(err)
	}
	ap := &ApprovalCard{ToolInput: raw, InputDigest: digest, State: ApprovalPending}
	app := NewApp()
	app.DisableLiveTerminal()
	thread := &Thread{}
	msg := &Message{}
	if app.resolveApproval(thread, msg, ap, agent.ApprovalAllowOnce) {
		t.Fatal("truncated input approved")
	}
	ap.InputExpanded = true
	if app.resolveApproval(thread, msg, ap, agent.ApprovalAllowOnce) {
		t.Fatal("unconfirmed input approved")
	}
	ap.InputConfirmed = true
	ap.ToolInput = append(ap.ToolInput, ' ')
	ap.InputDigest = "bad"
	if app.resolveApproval(thread, msg, ap, agent.ApprovalAllowOnce) {
		t.Fatal("mismatched digest approved")
	}
	if !strings.Contains(sanitizeApprovalDisplay("a\u202eb\x1b"), `\u202E`) || !strings.Contains(sanitizeApprovalDisplay("a\u200bb"), `\u200B`) {
		t.Fatal("invisible characters not escaped")
	}
}

func TestFocusedApprovalEnter(t *testing.T) {
	app, tester := newHeadlessApp(false, "en")
	th := app.activeThread()
	th.Messages = []*Message{{ID: "approval-message", Approvals: []*ApprovalCard{{ID: "approval-focus", Headline: "Synthetic", State: ApprovalPending}}}}
	app.syncThreadTurn(th)
	tester.Frame()
	ap := th.Messages[0].Approvals[0]
	if err := tester.Focus(app.t("chat.approveToolLabel")); err != nil {
		t.Fatal(err)
	}
	if !tester.Focused(app.t("chat.approveToolLabel")) {
		t.Fatal("approval button lost focus")
	}
	tester.Key(0, ui.KeyEnter)
	if ap.State != ApprovalApproved {
		t.Fatalf("focused button Enter did not approve: %v", ap.State)
	}
}
