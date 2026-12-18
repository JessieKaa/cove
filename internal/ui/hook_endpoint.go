package coveui

import "time"

// issueHookEndpoint creates a short-lived capability endpoint for one run.
// An empty result means no hook server is available; callers fail closed.
func (a *App) issueHookEndpoint(threadID, runID string, ttl time.Duration) (string, string) {
	if a == nil || a.HookServer == nil || threadID == "" {
		return "", ""
	}
	ep, err := a.HookServer.Issue(threadID, runID, ttl)
	if err != nil {
		return "", ""
	}
	return ep.URL, ep.Token
}
