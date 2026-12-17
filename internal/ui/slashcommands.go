package coveui

import (
	"fmt"
	"slices"
	"strings"

	"cove/internal/agent"
	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type slashCommandOption struct {
	Name        string
	Description string
	InputHint   string
	Source      string
	SourceInfo  agent.CommandSourceInfo
	LocalAction func()
}

func (a *App) slashCommandsForThread(pane *ChatPane, tab *ChatTab, t *Thread) []slashCommandOption {
	seen := map[string]bool{}
	var out []slashCommandOption

	add := func(opt slashCommandOption) {
		opt.Name = strings.TrimPrefix(strings.TrimSpace(opt.Name), "/")
		key := strings.ToLower(opt.Name)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, opt)
	}

	if t != nil {
		if t.supportsGoal() && (tab == nil || tab.pendingSwitch == nil) {
			description := a.t("goal.description")
			if t.Provider == ProviderDroid {
				description = a.t("goal.missions")
			}
			add(slashCommandOption{Name: goalPrefix(t.Provider, t), Description: description})
		}
		for _, c := range t.AvailableCommands {
			if tab != nil && tab.pendingSwitch != nil && agent.IsGoalCommand(agent.Provider(t.Provider), "/"+c.Name) {
				continue
			}
			add(slashCommandOption{
				Name:        c.Name,
				Description: c.Description,
				InputHint:   c.InputHint,
				Source:      c.Source,
				SourceInfo:  c.SourceInfo,
			})
		}
		switch t.Provider {
		case ProviderClaude, ProviderCodex, ProviderPi:
			add(slashCommandOption{Name: "compact", Description: a.t("chat.slashCompactDesc")})
		}
	}

	add(slashCommandOption{
		Name:        "review",
		Description: a.t("chat.slashReviewDesc"),
	})
	if t.canFork() {
		add(slashCommandOption{
			Name:        "fork",
			Description: a.t("chat.slashForkDesc"),
			LocalAction: func() {
				if tab != nil {
					tab.ComposerInput = ""
					tab.ensureComposerSig().Set("")
				}
				a.forkThreadToNewTab(pane, t)
			},
		})
	}
	// Preserve legacy ordering when the provider does not report sources.
	if slashCommandsGrouped(out) {
		slices.SortStableFunc(out, func(a, b slashCommandOption) int {
			return slashCommandGroup(a) - slashCommandGroup(b)
		})
	}
	return out
}

func slashCommandsGrouped(options []slashCommandOption) bool {
	for _, opt := range options {
		if opt.Source != "" {
			return true
		}
	}
	return false
}

func slashCommandGroup(opt slashCommandOption) int {
	switch opt.Source {
	case "skill":
		return 1
	case "extension":
		return 2
	case "prompt":
		return 3
	default:
		return 0
	}
}

func slashSourceLabel(info agent.CommandSourceInfo) string {
	for _, s := range []string{info.Origin, info.Source, info.Scope} {
		v := strings.TrimSpace(s)
		if strings.HasPrefix(strings.ToLower(v), "npm:") || strings.HasPrefix(strings.ToLower(v), "package:") {
			return v
		}
	}
	for _, s := range []string{info.Source, info.Origin, info.Scope} {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "builtin:") {
			return "builtin"
		}
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "builtin", "built-in":
			return "builtin"
		case "project", "local":
			return "project"
		case "user", "global":
			return "user"
		case "package", "npm":
			return "package"
		}
	}
	return ""
}

func slashCommandPrompt(t *Thread, prompt string) string {
	name, args := agent.SplitSlashCommand(prompt)
	if name != "review" || t.Provider == ProviderCodex {
		return prompt
	}
	for _, command := range t.AvailableCommands {
		if command.Name == name {
			return prompt
		}
	}
	const review = "Review the changes on the current branch. Report actionable findings with file and line references where available. Do not edit files."
	if args != "" {
		return review + "\n\n" + args
	}
	return review
}

func filterSlashCommands(all []slashCommandOption, input string) []slashCommandOption {
	raw := strings.TrimLeft(input, " \t")
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, " \t\n\r") {
		return nil
	}
	query := strings.ToLower(strings.TrimPrefix(raw, "/"))
	var matched []slashCommandOption
	for _, opt := range all {
		if query == "" || strings.Contains(strings.ToLower(strings.Join([]string{opt.Name, opt.Description, opt.Source, opt.SourceInfo.Source, opt.SourceInfo.Origin, opt.SourceInfo.Scope, opt.SourceInfo.Path, opt.SourceInfo.BaseDir, slashSourceLabel(opt.SourceInfo)}, " ")), query) {
			matched = append(matched, opt)
		}
	}
	return matched
}

func (a *App) activeSlashCommands(pane *ChatPane, tab *ChatTab, t *Thread, cur string) []slashCommandOption {
	if tab == nil || !strings.HasPrefix(strings.TrimLeft(cur, " \t"), "/") {
		return nil
	}
	if t != nil && tab.pendingSwitch == nil && tab.edit == nil && agent.IsGoalCommand(agent.Provider(t.Provider), cur) {
		return nil
	}
	return filterSlashCommands(a.slashCommandsForThread(pane, tab, t), cur)
}

func (a *App) applySlashCommandOption(pane *ChatPane, tab *ChatTab, composerSig *ui.Signal[string], opt slashCommandOption) {
	a.focusPane(pane)
	if opt.LocalAction != nil {
		opt.LocalAction()
		return
	}
	next := "/" + opt.Name + " "
	tab.ComposerInput = next
	tab.slashDismissed = false
	composerSig.Set(next)
	a.markChat()
}

func (a *App) handleSlashMenuKey(pane *ChatPane, tab *ChatTab, t *Thread, composerSig *ui.Signal[string], k ui.TextKey) bool {
	if tab == nil || composerSig == nil || k.Mods != 0 {
		return false
	}
	cur := composerSig.Peek()
	if cur != tab.slashLastInput {
		tab.slashLastInput = cur
		tab.slashDismissed = false
		if tab.slashSelSig != nil {
			tab.slashSelSig.Set(0)
		}
	}
	if tab.slashDismissed {
		return false
	}
	matches := a.activeSlashCommands(pane, tab, t, cur)
	if len(matches) == 0 {
		return false
	}
	if tab.slashSelSig == nil {
		tab.slashSelSig = ui.NewSignal(0)
	}
	switch k.Key {
	case ui.KeyDown:
		next := (tab.slashSelSig.Peek() + 1) % len(matches)
		tab.slashSelSig.Set(next)
		return true
	case ui.KeyUp:
		next := (tab.slashSelSig.Peek() - 1 + len(matches)) % len(matches)
		tab.slashSelSig.Set(next)
		return true
	case ui.KeyEscape:
		tab.slashDismissed = true
		a.markChat()
		return true
	case ui.KeyTab:
		idx := max(0, min(tab.slashSelSig.Peek(), len(matches)-1))
		a.applySlashCommandOption(pane, tab, composerSig, matches[idx])
		return true
	case ui.KeyEnter:
		idx := max(0, min(tab.slashSelSig.Peek(), len(matches)-1))
		opt := matches[idx]
		// If the user already typed the exact command name (e.g. "/review"),
		// allow Enter to submit directly; otherwise complete the highlighted
		// partial prefix (e.g. "/f" -> "/fork ").
		if opt.LocalAction != nil || !strings.EqualFold(strings.TrimSpace(cur), "/"+opt.Name) {
			a.applySlashCommandOption(pane, tab, composerSig, opt)
			return true
		}
	}
	return false
}

func (a *App) renderSlashCommandMenu(pal components.Palette, pane *ChatPane, tab *ChatTab, t *Thread, composerSig *ui.Signal[string]) {
	if tab == nil || composerSig == nil {
		return
	}
	cur := composerSig.Get()
	if cur != tab.slashLastInput {
		tab.slashLastInput = cur
		tab.slashDismissed = false
	}
	if tab.slashDismissed || !strings.HasPrefix(strings.TrimLeft(cur, " \t"), "/") {
		return
	}
	_ = a.sig.chatRev.Get()
	if t != nil {
		trackRev(&t.sessionRev)
	}
	matches := a.activeSlashCommands(pane, tab, t, cur)
	if len(matches) == 0 {
		return
	}
	grouped := slashCommandsGrouped(a.slashCommandsForThread(pane, tab, t))
	if tab.slashSelSig == nil {
		tab.slashSelSig = ui.NewSignal(0)
	}
	selSig := tab.slashSelSig

	components.Card(pal).Key("slash-menu-"+tab.ID).Style(style.Width(style.Fill), style.Padding(6), style.Gap(2)).Children(func() {
		ui.Text(a.t("chat.slashCommands")).
			Style(style.FontSize(11), style.FontWeight(components.WeightMedium), style.TextColor(pal.TextMuted), style.Padding(2, 8))

		ui.ScrollView().Key("slash-scroll-"+tab.ID).Style(style.Width(style.Fill), style.MaxHeight(220)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				lastGroup := -1
				for idx, item := range matches {
					group := slashCommandGroup(item)
					if grouped && group != lastGroup {
						keys := []string{"chat.slashLocal", "chat.slashSkills", "chat.slashExtensions", "chat.slashPrompts"}
						ui.Text(a.t(keys[group])).Style(style.FontSize(11), style.FontWeight(components.WeightMedium), style.TextColor(pal.TextMuted), style.Padding(4, 8))
						lastGroup = group
					}
					i := idx
					opt := item
					row := ui.ButtonBase().Key(fmt.Sprintf("slash-opt-%s-%s-%d", tab.ID, opt.Name, idx)).
						Label("/"+opt.Name).
						Style(
							style.Width(style.Fill),
							style.Padding(6, 8),
							style.Radius(8),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
							style.Gap(10),
							style.Cursor(style.CursorPointer),
							style.Background(func() style.Color {
								sel := selSig.Get()
								if sel < 0 || sel >= len(matches) {
									sel = 0
								}
								if sel == i {
									return pal.SurfaceHover
								}
								return style.Transparent
							}),
							style.Hover(style.Background(pal.SurfaceHover)),
							components.HoverTransition,
						).
						OnHover(func(in bool) {
							if in {
								selSig.Set(i)
							}
						}).
						OnClick(func() {
							a.applySlashCommandOption(pane, tab, composerSig, opt)
						})
					row.Children(func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
							ui.Text("/"+opt.Name).
								Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true), style.NoShrink(true))
							if opt.Description != "" {
								ui.Text(opt.Description).
									Style(style.FontSize(11.5), style.TextColor(pal.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
							}
						})
						if label := slashSourceLabel(opt.SourceInfo); label != "" {
							switch label {
							case "builtin", "user", "project", "package":
								label = a.t("pi.source." + label)
							}
							ui.Text(label).Style(style.FontSize(10.5), style.TextColor(pal.TextMuted), style.SingleLine(true), style.NoShrink(true))
						}
						if opt.InputHint != "" {
							ui.Text(opt.InputHint).
								Style(style.Font(pal.EffectiveMonoFont()), style.FontSize(10.5), style.TextColor(pal.TextMuted), style.SingleLine(true), style.NoShrink(true))
						}
					})
				}
			})
		})
	})
}
