package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// piAgentDir returns the Pi configuration directory, honoring Pi's own
// PI_CODING_AGENT_DIR override just like the CLI and SDK do.
func piAgentDir() string {
	if v := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent")
}

type piSettingsScope struct {
	EnabledModels *[]string `json:"enabledModels"`
}

func piReadSettingsScope(path string) (*piSettingsScope, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var raw struct {
		EnabledModels json.RawMessage `json:"enabledModels"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil, false
	}
	if len(raw.EnabledModels) == 0 {
		return &piSettingsScope{}, false
	}
	var patterns []string
	if json.Unmarshal(raw.EnabledModels, &patterns) != nil {
		return &piSettingsScope{}, true
	}
	return &piSettingsScope{EnabledModels: &patterns}, true
}

func piTrustedProject(agentDir, dir string) bool {
	return piTrustedDir(filepath.Join(agentDir, "trust.json"), dir)
}

// piTrustedDir checks path-prefix trust. Both the queried directory and trust
// keys are canonicalized through symlinks (e.g. /var -> /private/var on macOS).
func piTrustedDir(trustPath, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	dir = piCanonicalPath(dir)
	var trust map[string]*bool
	data, err := os.ReadFile(trustPath)
	if err != nil || json.Unmarshal(data, &trust) != nil {
		return false
	}
	normalized := make(map[string]*bool, len(trust))
	for key, value := range trust {
		if strings.TrimSpace(key) == "" {
			continue
		}
		if !filepath.IsAbs(key) {
			continue
		}
		normalized[piCanonicalPath(filepath.Clean(key))] = value
	}
	for {
		if v := normalized[dir]; v != nil {
			return *v
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func piCanonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// piEnabledModelScope returns the effective enabledModels patterns for workdir.
// A trusted project's .pi/settings.json overrides the user-level setting, as in
// Pi's SettingsManager. An absent setting returns nil (all models available);
// an explicitly empty list also means no filtering, matching pi-web's visible
// model resolver.
func piEnabledModelScope(workdir string) []string {
	agentDir := piAgentDir()
	var selected *[]string
	if workdir != "" && piTrustedProject(agentDir, workdir) {
		if scope, present := piReadSettingsScope(filepath.Join(workdir, ".pi", "settings.json")); present && scope.EnabledModels != nil {
			selected = scope.EnabledModels
		}
	}
	if selected == nil {
		if scope, present := piReadSettingsScope(filepath.Join(agentDir, "settings.json")); present && scope.EnabledModels != nil {
			selected = scope.EnabledModels
		}
	}
	if selected == nil {
		return nil
	}
	out := make([]string, 0, len(*selected))
	for _, pattern := range *selected {
		if trimmed := strings.TrimSpace(pattern); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func piThinkingLevelSuffix(s string) bool {
	switch s {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

func piSplitThinkingSuffix(pattern string) (base string) {
	idx := strings.LastIndex(pattern, ":")
	if idx > 0 && piThinkingLevelSuffix(pattern[idx+1:]) {
		return pattern[:idx]
	}
	return pattern
}

func piPatternHasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

// piGlobMatch matches a Pi model scope glob (case-insensitive minimatch-like):
// ** matches any characters including /, * matches within one path segment,
// and ? matches one non-separator character.
func piGlobMatch(pattern, value string) bool {
	var b strings.Builder
	b.WriteString("(?i)^")
	runes := []rune(pattern)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				for i+1 < len(runes) && runes[i+1] == '*' {
					i++
				}
				b.WriteString(".*")
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			end := i + 1
			if end < len(runes) && (runes[end] == '!' || runes[end] == '^') {
				end++
			}
			if end < len(runes) && runes[end] == ']' {
				end++
			}
			for end < len(runes) && runes[end] != ']' {
				end++
			}
			if end >= len(runes) {
				b.WriteString(`\[`)
				continue
			}
			class := string(runes[i+1 : end])
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i = end
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return strings.EqualFold(pattern, value)
	}
	return re.MatchString(value)
}

func piFuzzyMatches(text string, modelID, name string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(strings.ToLower(modelID), lower) ||
		(name != "" && strings.Contains(strings.ToLower(name), lower))
}

func piBestFuzzyMatch(candidates []struct{ provider, id, name string }) string {
	if len(candidates) == 0 {
		return ""
	}
	isAlias := func(id string) bool {
		if strings.HasSuffix(id, "-latest") {
			return true
		}
		matched, _ := regexp.MatchString(`-\d{8}$`, id)
		return !matched
	}
	aliases := make([]int, 0, len(candidates))
	for i, c := range candidates {
		if isAlias(c.id) {
			aliases = append(aliases, i)
		}
	}
	idxs := aliases
	if len(idxs) == 0 {
		for i := range candidates {
			idxs = append(idxs, i)
		}
	}
	best := idxs[0]
	for _, idx := range idxs[1:] {
		if candidates[idx].id > candidates[best].id {
			best = idx
		}
	}
	return candidates[best].id
}

type piScopedModel struct {
	provider, id, name string
}

// filterPiScopedModels keeps models whose provider/id is in Pi's enabledModels
// scope. It implements Pi's resolveModelScopeFromModels semantics closely
// enough for exact provider/id, bare id, fuzzy text, globs and :thinking
// suffixes (the thinking suffix is stripped for membership).
func filterPiScopedModels[T any](models []T, workdir string, unpack func(T) (provider, id, name string)) []T {
	patterns := piEnabledModelScope(workdir)
	if len(patterns) == 0 || len(models) == 0 {
		return models
	}
	type ref struct {
		idx      int
		provider string
		id       string
		name     string
	}
	refs := make([]ref, 0, len(models))
	for i, model := range models {
		provider, id, name := unpack(model)
		refs = append(refs, ref{idx: i, provider: provider, id: id, name: name})
	}
	allowed := make([]bool, len(models))
	fuzzyRefs := func(text string) []ref {
		var out []ref
		for _, r := range refs {
			if piFuzzyMatches(text, r.id, r.name) {
				out = append(out, r)
			}
		}
		return out
	}
	for _, rawPattern := range patterns {
		pattern := piSplitThinkingSuffix(rawPattern)
		if pattern == "" {
			continue
		}
		if piPatternHasGlob(pattern) {
			for _, r := range refs {
				full := r.provider + "/" + r.id
				if piGlobMatch(pattern, full) || piGlobMatch(pattern, r.id) {
					allowed[r.idx] = true
				}
			}
			continue
		}
		lower := strings.ToLower(pattern)
		var exact []ref
		for _, r := range refs {
			if strings.ToLower(r.provider+"/"+r.id) == lower || strings.ToLower(r.id) == lower {
				exact = append(exact, r)
			}
		}
		if len(exact) > 0 {
			for _, r := range exact {
				allowed[r.idx] = true
			}
			continue
		}
		// Provider-prefixed fuzzy: provider names may themselves contain slashes,
		// so match the longest configured provider prefix present in models.
		var providerMatches []ref
		bestPrefix := ""
		for _, r := range refs {
			p := strings.ToLower(r.provider)
			if p == "" || !strings.HasPrefix(lower, p+"/") {
				continue
			}
			if len(p) > len(bestPrefix) {
				bestPrefix = p
				providerMatches = providerMatches[:0]
			}
			if len(p) == len(bestPrefix) {
				if r.provider != "" && len(providerMatches) == 0 || strings.EqualFold(r.provider, bestPrefix) {
					providerMatches = append(providerMatches, r)
				}
			}
		}
		candidates := fuzzyRefs(pattern)
		if bestPrefix != "" {
			rest := pattern[len(bestPrefix)+1:]
			candidates = candidates[:0]
			for _, r := range refs {
				if strings.EqualFold(r.provider, bestPrefix) && piFuzzyMatches(rest, r.id, r.name) {
					candidates = append(candidates, r)
				}
			}
		}
		if len(candidates) == 0 {
			continue
		}
		simple := make([]struct{ provider, id, name string }, 0, len(candidates))
		for _, c := range candidates {
			simple = append(simple, struct{ provider, id, name string }{c.provider, c.id, c.name})
		}
		bestID := piBestFuzzyMatch(simple)
		for _, r := range candidates {
			if r.id == bestID {
				allowed[r.idx] = true
			}
		}
	}
	out := make([]T, 0, len(models))
	for i, model := range models {
		if allowed[i] {
			out = append(out, model)
		}
	}
	return out
}

func filterPiModelChoices(models []ModelChoice, workdir string) []ModelChoice {
	if len(models) == 0 {
		return models
	}
	// Keep the synthetic "Default (CLI)" entry, and filter provider models.
	out := make([]ModelChoice, 0, len(models))
	var scoped []ModelChoice
	var scopedSrc []ModelChoice
	for _, model := range models {
		if strings.TrimSpace(model.ID) == "" {
			out = append(out, model)
			continue
		}
		scopedSrc = append(scopedSrc, model)
	}
	if len(scopedSrc) > 0 {
		scoped = filterPiScopedModels(scopedSrc, workdir, func(m ModelChoice) (string, string, string) {
			provider, id, _ := strings.Cut(m.ID, "/")
			return provider, id, m.Label
		})
	}
	for _, model := range models {
		if strings.TrimSpace(model.ID) == "" {
			continue
		}
		for _, allowed := range scoped {
			if allowed.ID == model.ID {
				out = append(out, model)
				break
			}
		}
	}
	return out
}

func filterPiModels(models []PiModel, workdir string) []PiModel {
	return filterPiScopedModels(models, workdir, func(m PiModel) (string, string, string) {
		return m.Provider, m.ID, m.Name
	})
}
