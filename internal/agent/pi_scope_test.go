package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writePiScopeSettings(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// piTrustJSON encodes trust keys so Windows backslashes stay valid JSON.
func piTrustJSON(t *testing.T, key string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]bool{key: true})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestPiEnabledModelScopeFiltersCallerScope(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	writePiScopeSettings(t, filepath.Join(agentDir, "settings.json"), `{
		"enabledModels": [
			"cpa_local/**",
			"cpa/gpt-6.1-sol",
			"acp/codebuddy/deepseek-v4.1-flash",
			"codebuddy/hy4flash:high"
		]
	}`)
	models := []PiModel{
		{Provider: "openai", ID: "gpt-5", Name: "GPT-5"},
		{Provider: "cpa", ID: "gpt-6.1-sol", Name: "GPT 6.1 Sol"},
		{Provider: "cpa", ID: "gpt-6.3-astra", Name: "GPT 6.3 Astra"},
		{Provider: "cpa_local", ID: "mmyds/deepseek-v4-flash", Name: "DeepSeek"},
		{Provider: "acp", ID: "codebuddy/deepseek-v4.1-flash", Name: "DS ACP"},
		{Provider: "acp", ID: "codebuddy/glm-5.4", Name: "GLM ACP"},
		{Provider: "codebuddy", ID: "hy4flash", Name: "HY4 Flash"},
		{Provider: "codebuddy", ID: "hy4std", Name: "HY4 Std"},
	}
	got := filterPiModels(models, "")
	want := []string{"cpa/gpt-6.1-sol", "cpa_local/mmyds/deepseek-v4-flash", "acp/codebuddy/deepseek-v4.1-flash", "codebuddy/hy4flash"}
	var ids []string
	for _, m := range got {
		ids = append(ids, m.Provider+"/"+m.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("filtered models = %v, want %v", ids, want)
	}
}

func TestPiEnabledModelScopeBlankSettingsShowAll(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	writePiScopeSettings(t, filepath.Join(agentDir, "settings.json"), `{}`)
	models := []PiModel{{Provider: "openai", ID: "gpt-5"}, {Provider: "cpa", ID: "x"}}
	if got := filterPiModels(models, ""); len(got) != 2 {
		t.Fatalf("got %d models, want all", len(got))
	}
	writePiScopeSettings(t, filepath.Join(agentDir, "settings.json"), `{"enabledModels":[]}`)
	if got := filterPiModels(models, ""); len(got) != 2 {
		t.Fatalf("empty scope got %d models, want all", len(got))
	}
}

func TestPiEnabledModelScopeProjectOverrideAndTrust(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	writePiScopeSettings(t, filepath.Join(agentDir, "settings.json"), `{"enabledModels":["global/*"]}`)
	workdir := t.TempDir()
	writePiScopeSettings(t, filepath.Join(workdir, ".pi", "settings.json"), `{"enabledModels":["project/model"]}`)
	models := []PiModel{
		{Provider: "global", ID: "x"},
		{Provider: "project", ID: "model"},
	}
	if got := filterPiModels(models, workdir); len(got) != 1 || got[0].Provider != "global" {
		t.Fatalf("untrusted project must not override global: %+v", got)
	}
	writePiScopeSettings(t, filepath.Join(agentDir, "trust.json"), piTrustJSON(t, workdir))
	if got := filterPiModels(models, workdir); len(got) != 1 || got[0].Provider != "project" {
		t.Fatalf("trusted project should override global: %+v", got)
	}
}

func TestPiTrustedProjectCanonicalizesSymlinkedPaths(t *testing.T) {
	agentDir := t.TempDir()
	realRoot := t.TempDir()
	aliasRoot := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	realProject := filepath.Join(realRoot, "project")
	aliasProject := filepath.Join(aliasRoot, "project")
	if err := os.MkdirAll(realProject, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	writePiScopeSettings(t, filepath.Join(agentDir, "trust.json"), piTrustJSON(t, aliasProject))
	if !piTrustedProject(agentDir, realProject) {
		t.Fatal("raw symlink trust key must match canonical workdir")
	}
	writePiScopeSettings(t, filepath.Join(agentDir, "trust.json"), piTrustJSON(t, realProject))
	if !piTrustedProject(agentDir, aliasProject) {
		t.Fatal("canonical trust key must match symlinked workdir")
	}
}

func TestPiEnabledModelScopeFuzzyAndChoice(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	writePiScopeSettings(t, filepath.Join(agentDir, "settings.json"), `{"enabledModels":["*sonnet*","acme/*:high"]}`)
	models := []PiModel{
		{Provider: "anthropic", ID: "claude-sonnet-5-5", Name: "Sonnet"},
		{Provider: "other", ID: "sonnet-4", Name: "Other Sonnet"},
		{Provider: "acme", ID: "fast", Name: "Fast"},
		{Provider: "nope", ID: "fast", Name: "Nope"},
	}
	got := filterPiModels(models, "")
	if len(got) != 3 {
		t.Fatalf("got %+v, want 3 glob matches", got)
	}
	choices := filterPiModelChoices(parsePiModels("anthropic  claude-sonnet-5-5  1M  16K  yes  yes\nopenai  gpt-5  400K  128K  yes  yes\n"), "")
	var ids []string
	for _, c := range choices {
		if c.ID != "" {
			ids = append(ids, c.ID)
		}
	}
	if !slices.Equal(ids, []string{"anthropic/claude-sonnet-5-5"}) {
		t.Fatalf("choices = %v", ids)
	}
}
