package coveui

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type piMCPViewState struct {
	open, loading, loaded      bool
	workdir                    string
	servers                    []agent.PiMCPServer
	err                        string
	updated                    time.Time
	cancel                     context.CancelFunc
	seq                        uint64
	expanded                   map[string]bool
	search, name, command      *ui.Signal[string]
	confirmAction, confirmName string
}

func (a *App) piMCPWorkdir() string {
	if th := a.activeThread(); th != nil && th.Provider == ProviderPi {
		return a.effectiveWorkDir(th)
	}
	return a.effectiveWorkDir(nil)
}

func (a *App) closePiMCP() {
	st := &a.piMCP
	st.open = false
	st.seq++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.loading = false
	st.confirmAction, st.confirmName = "", ""
}

// A single in-flight request per panel; explicit live checks bypass the cache.
func (a *App) loadPiMCP(live bool) {
	st := &a.piMCP
	ctl, ok := a.Runner.(agent.PiController)
	if !ok || st.loading {
		return
	}
	dir := a.piMCPWorkdir()
	if !live && st.loaded && st.workdir == dir && time.Since(st.updated) < 45*time.Second {
		return
	}
	st.seq++
	seq := st.seq
	ctx, cancel := context.WithTimeout(a.lifecycleContext(), 25*time.Second)
	st.cancel = cancel
	st.loading = true
	st.err = ""
	st.workdir = dir
	go func() {
		servers, err := ctl.PiMCPServers(ctx, dir, live)
		cancel()
		a.postOnUI(func() {
			if st.seq != seq {
				return
			}
			st.cancel = nil
			st.loading = false
			if err != nil {
				st.err = err.Error()
			}
			if err == nil || servers != nil {
				st.servers = servers
				st.loaded = true
				st.updated = time.Now()
			}
			a.markSettings()
		})
	}()
}

func (a *App) piMCPAction(action, name, command string) {
	st := &a.piMCP
	ctl, ok := a.Runner.(agent.PiController)
	if !ok || st.loading || name == "" {
		return
	}
	args := []string{action, name}
	if action == "add" {
		if strings.TrimSpace(command) == "" {
			return
		}
		args = append(args, "--", strings.TrimSpace(command))
	}
	st.seq++
	seq := st.seq
	dir := a.piMCPWorkdir()
	ctx, cancel := context.WithTimeout(a.lifecycleContext(), 30*time.Second)
	st.cancel = cancel
	st.loading = true
	st.confirmAction, st.confirmName = "", ""
	go func() {
		output, err := ctl.PiMCPAction(ctx, dir, args...)
		cancel()
		a.postOnUI(func() {
			if st.seq != seq {
				return
			}
			st.cancel = nil
			st.loading = false
			if err != nil {
				a.toast(a.tf("pi.controlError", map[string]any{"error": err.Error()}))
				st.err = err.Error()
				a.markSettings()
				return
			}
			if strings.TrimSpace(output) != "" {
				a.toast(output)
			}
			st.loaded = false
			a.loadPiMCP(false)
			a.markSettings()
		})
	}()
}

func piMCPReadOnly(server agent.PiMCPServer) bool {
	return strings.HasPrefix(strings.ToLower(server.Source), "extension:") || strings.EqualFold(server.Scope, "extension")
}

func piSafeTransport(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Hostname()
	}
	if fields := strings.Fields(raw); len(fields) > 0 {
		return filepath.Base(fields[0])
	}
	return ""
}

func (a *App) renderPiMCP(pal components.Palette) {
	st := &a.piMCP
	_, supported := a.Runner.(agent.PiController)
	components.SettingRow(pal, a.t("pi.mcp.title"), a.t("pi.mcp.desc"), func() {
		if !supported {
			ui.Text(a.t("pi.mcp.unsupported")).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
			return
		}
		components.SecondaryButton(pal, a.t("pi.mcp.open"), nil).Key("pi-mcp-open").OnClick(func() {
			st.open = !st.open
			if st.open {
				a.loadPiMCP(false)
			} else {
				a.closePiMCP()
			}
			a.markSettings()
		})
	})
	if !st.open || !supported {
		return
	}
	if st.search == nil {
		st.search = ui.NewSignal("")
		st.name = ui.NewSignal("")
		st.command = ui.NewSignal("")
		st.expanded = map[string]bool{}
	}
	ui.Column().Key("pi-mcp-panel").Style(s.Width(s.Fill), s.Gap(8), s.Padding(12, 0)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			components.SearchInput(pal, st.search, a.t("pi.mcp.search"), icons.search).Key("pi-mcp-search").Style(s.Grow(1), s.MinWidth(0))
			btn := components.SecondaryButton(pal, a.t("pi.mcp.refresh"), icons.refresh).Key("pi-mcp-refresh")
			if st.loading {
				btn.Disabled(true)
			} else {
				btn.OnClick(func() { a.loadPiMCP(true); a.markSettings() })
			}
		})
		if st.loading {
			ui.Text(a.t("pi.mcp.loading")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		}
		if st.err != "" {
			ui.Text(st.err).Style(s.FontSize(12), s.TextColor(pal.Danger))
		}
		if st.loaded && len(st.servers) == 0 {
			ui.Text(a.t("pi.mcp.empty")).Style(s.FontSize(12), s.TextColor(pal.TextMuted))
		}
		ui.Dynamic(func() {
			query := strings.ToLower(strings.TrimSpace(st.search.Get()))
			for _, item := range st.servers {
				srv := item
				matched := query == "" || strings.Contains(strings.ToLower(srv.Name), query)
				var tools []string
				for _, tool := range srv.Tools {
					if query == "" || strings.Contains(strings.ToLower(tool), query) {
						tools = append(tools, tool)
					}
				}
				if !matched && len(tools) == 0 {
					continue
				}
				ui.Column().Key("pi-mcp-server-"+srv.Name).Style(s.Width(s.Fill), s.Gap(4), s.Padding(8), s.Background(pal.SurfaceMuted), s.Radius(8)).Children(func() {
					state := a.t("pi.mcp.disabled")
					if srv.Enabled {
						state = a.t("pi.mcp.enabled")
					}
					ui.Text(srv.Name+" · "+srv.State+" · "+state).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true))
					var details []string
					for _, value := range []string{srv.Exposure, srv.Scope, srv.Source, piSafeTransport(srv.Transport)} {
						if value != "" {
							details = append(details, value)
						}
					}
					ui.Text(strings.Join(details, " · ")).Style(s.FontSize(11), s.TextColor(pal.TextMuted), s.SingleLine(true))
					if srv.Error != "" {
						ui.Text(srv.Error).Style(s.FontSize(11), s.TextColor(pal.Danger))
					}
					ui.Row().Style(s.Gap(6), s.Wrap(true)).Children(func() {
						components.GhostButton(pal, a.tf("pi.mcp.tools", map[string]any{"count": len(srv.Tools)}), nil, pal.TextSecondary, false).Key("pi-mcp-tools-" + srv.Name).OnClick(func() { st.expanded[srv.Name] = !st.expanded[srv.Name]; a.markSettings() })
						if piMCPReadOnly(srv) {
							return
						}
						for _, action := range []string{"remove", "login", "logout"} {
							action := action
							components.GhostButton(pal, a.t("pi.mcp."+action), nil, pal.TextSecondary, false).Key("pi-mcp-" + action + "-" + srv.Name).OnClick(func() { st.confirmAction, st.confirmName = action, srv.Name; a.markSettings() })
						}
					})
					if st.expanded[srv.Name] {
						limit := min(40, len(tools))
						for i := 0; i < limit; i++ {
							ui.Text(tools[i]).Style(s.FontSize(11), s.TextColor(pal.TextSecondary), s.SingleLine(true))
						}
						if len(tools) > limit {
							ui.Text(a.t("pi.mcp.refineSearch")).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
						}
					}
				})
			}
		})
		ui.Text(a.t("pi.mcp.addHint")).Style(s.FontSize(11), s.TextColor(pal.TextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			components.TextField(pal, "pi-mcp-name", st.name, a.t("pi.mcp.name")).Style(s.Grow(1), s.MinWidth(0))
			components.TextField(pal, "pi-mcp-command", st.command, a.t("pi.mcp.command")).Style(s.Grow(1), s.MinWidth(0))
			components.SecondaryButton(pal, a.t("pi.mcp.add"), nil).Key("pi-mcp-add").OnClick(func() { st.confirmAction, st.confirmName = "add", strings.TrimSpace(st.name.Peek()); a.markSettings() })
		})
		if st.confirmAction != "" && st.confirmName != "" {
			ui.Column().Key("pi-mcp-confirm").Style(s.Gap(6)).Children(func() {
				ui.Text(a.tf("pi.mcp.confirm", map[string]any{"action": a.t("pi.mcp." + st.confirmAction), "name": st.confirmName})).Style(s.FontSize(12), s.TextColor(pal.Warning))
				ui.Row().Style(s.Gap(6)).Children(func() {
					components.SecondaryButton(pal, a.t("rename.cancel"), nil).OnClick(func() { st.confirmAction, st.confirmName = "", ""; a.markSettings() })
					components.PrimaryButton(pal, a.t("pi.mcp.confirmButton"), nil).Key("pi-mcp-confirm-action").OnClick(func() { a.piMCPAction(st.confirmAction, st.confirmName, st.command.Peek()); a.markSettings() })
				})
			})
		}
	})
}
