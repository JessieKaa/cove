package coveui

import (
	"testing"

	"cove/internal/agent"
	"cove/internal/components"
)

func TestDoubaoRegistrationAndModels(t *testing.T) {
	mockCLIPath(t, ProviderDoubao)
	app := NewApp()
	app.DisableLiveTerminal()
	app.RefreshCLIStatus()
	if !app.canSelectAgent(ProviderDoubao) {
		t.Fatal("Doubao should be selectable when installed")
	}
	if providerDisplayName(ProviderDoubao) != "豆包 CLI" {
		t.Fatal("unexpected display name")
	}
	if providerIcon(ProviderDoubao) == nil || providerIcon(ProviderDoubao) == providerIcon(ProviderClaude) {
		t.Fatal("missing Doubao icon")
	}
	_ = providerColor(ProviderDoubao, components.NewPalette(false))
	_ = providerColor(ProviderDoubao, components.NewPalette(true))
	choices := agent.ParseDoubaoModels([]byte(`{"type":"result","result":{"type":"model_list","models":[{"id":"9","name":"Auto","is_default":true,"efforts":["low","high"],"default_effort":"high"}]}}`))
	app.ProviderModels[ProviderDoubao] = choices
	models := app.modelsForProvider(ProviderDoubao)
	if len(models) != 1 || models[0].Label != "Auto" || models[0].DefaultEffort != "high" || len(models[0].Efforts) != 2 {
		t.Fatalf("unexpected models: %+v", models)
	}
	opts := agent.PermissionChoices(agent.ProviderDoubao)
	if len(opts) != 4 || opts[2].ID != agent.ModeDoubaoPlan || !opts[3].Danger {
		t.Fatalf("unexpected permissions: %+v", opts)
	}
}
