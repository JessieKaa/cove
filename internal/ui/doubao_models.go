package coveui

import (
	"cove/internal/agent"
	"strings"
)

// clampDoubaoModelEffort never sends an effort outside the chosen model's catalog.
// Prefer the nearest lower known level, then the model's advertised default.
func clampDoubaoModelEffort(models []agent.ModelChoice, modelID, effort string) string {
	if modelID == "" {
		return effort
	} // Let the account's default model choose.
	for _, m := range models {
		if m.ID != modelID {
			continue
		}
		if len(m.Efforts) == 0 {
			return ""
		}
		supported := func(level string) bool {
			for _, e := range m.Efforts {
				if strings.EqualFold(e.Level, level) {
					return true
				}
			}
			return false
		}
		if supported(effort) {
			return effort
		}
		order := []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
		rank := -1
		for i, level := range order {
			if strings.EqualFold(level, effort) {
				rank = i
				break
			}
		}
		for i := rank - 1; i >= 0; i-- {
			if supported(order[i]) {
				return order[i]
			}
		}
		if supported(m.DefaultEffort) {
			return m.DefaultEffort
		}
		return m.Efforts[0].Level
	}
	return effort // Unknown catalog: leave explicit user selection untouched.
}
