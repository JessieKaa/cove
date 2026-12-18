package coveui

import (
	"cove/internal/agent"
	"cove/internal/security"
)

const approvalInputPreviewLimit = 16 * 1024

// sanitizeApprovalDisplay makes invisible and direction-changing characters explicit.
func sanitizeApprovalDisplay(s string) string {
	return security.SanitizeDisplay(s)
}

func approvalInputValid(ap *ApprovalCard) bool {
	if ap.InputUnparsed {
		return false
	}
	if len(ap.ToolInput) == 0 && ap.InputDigest == "" {
		return true
	} // legacy non-ACP providers
	digest, err := agent.ApprovalInputDigest(ap.ToolInput)
	return err == nil && digest == ap.InputDigest
}
