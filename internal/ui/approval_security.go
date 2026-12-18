package coveui

import (
	"fmt"
	"strings"
	"unicode"

	"cove/internal/agent"
)

const approvalInputPreviewLimit = 16 * 1024

// sanitizeApprovalDisplay makes invisible and direction-changing characters explicit.
func sanitizeApprovalDisplay(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			fmt.Fprintf(&b, "\\u%04X", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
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
