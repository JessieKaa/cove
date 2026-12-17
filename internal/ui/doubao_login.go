package coveui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cove/internal/agent"
	"cove/internal/components"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type doubaoLoginSession interface {
	Status() agent.DoubaoLoginStatus
	Done() <-chan struct{}
	Cancel()
	Close()
}

type doubaoAccountState struct {
	auth          agent.DoubaoAuthStatus
	checked       time.Time
	checking      bool
	authSeq       uint64
	loginSeq      uint64
	session       doubaoLoginSession
	starting      bool
	status        agent.DoubaoLoginStatus
	image         ui.ImageSource
	modal         *ui.Signal[bool]
	confirm       *ui.Signal[bool]
	confirmSwitch bool
	changing      bool
	closed        bool
}

func (a *App) initDoubao() {
	if a.doubao.modal == nil {
		a.doubao.modal = ui.NewSignal(false)
	}
	if a.doubao.confirm == nil {
		a.doubao.confirm = ui.NewSignal(false)
	}
}
func resolveDoubaoBinary(path string) string {
	if path != "" {
		return path
	}
	p, _ := agent.ResolveDoubaoBinary()
	return p
}
func maskDoubaoID(id string) string {
	r := []rune(id)
	if len(r) == 0 {
		return ""
	}
	if len(r) <= 4 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}
func (a *App) refreshDoubaoAuth(force, verify bool) {
	d := &a.doubao
	if d.closed || d.changing || (!force && (d.checking || time.Since(d.checked) < 30*time.Second)) {
		return
	}
	d.authSeq++
	seq := d.authSeq
	d.checking = true
	probe := a.probeDoubaoAuthFunc
	if probe == nil {
		probe = agent.ProbeDoubaoAuth
	}
	ctx := a.lifecycleContext()
	path := a.CLIStatus[agent.ProviderDoubao].Path
	go func() {
		status := probe(ctx, resolveDoubaoBinary(path), verify)
		a.runOnUI(func() {
			if d.closed || seq != d.authSeq {
				return
			}
			d.auth = status
			d.checked = time.Now()
			d.checking = false
		})
	}()
}
func (a *App) clearDoubaoCatalog() {
	for key := range a.modelCatalogs {
		if key.provider == ProviderDoubao {
			delete(a.modelCatalogs, key)
		}
	}
	delete(a.DefaultModels, ProviderDoubao)
	delete(a.DefaultEfforts, ProviderDoubao)
	a.ProviderModels[ProviderDoubao] = agent.DefaultModels(agent.ProviderDoubao)
}
func (a *App) refreshDoubaoModels() {
	a.clearDoubaoCatalog()
	if a.Win != nil {
		a.refreshWorkspaceModelsAsync(ProviderDoubao, "")
	}
}
func (a *App) startDoubaoLogin() {
	a.initDoubao()
	d := &a.doubao
	if d.closed || d.starting || d.session != nil || d.changing {
		return
	}
	if d.auth.State == agent.DoubaoAuthOK {
		a.toast(a.t("doubao.signedIn"))
		return
	}
	d.loginSeq++
	seq := d.loginSeq
	d.starting = true
	d.status = agent.DoubaoLoginStatus{State: agent.DoubaoLoginStarting}
	d.image = nil
	d.modal.Set(true)
	start := a.startDoubaoLoginFunc
	if start == nil {
		start = func(ctx context.Context, p string) (doubaoLoginSession, error) { return agent.StartDoubaoLogin(ctx, p) }
	}
	ctx := a.lifecycleContext()
	path := a.CLIStatus[agent.ProviderDoubao].Path
	go func() {
		session, err := start(ctx, resolveDoubaoBinary(path))
		if err != nil {
			a.runOnUI(func() {
				if !d.closed && d.loginSeq == seq {
					d.starting = false
					d.status.State = agent.DoubaoLoginFailed
				}
			})
			return
		}
		a.runOnUI(func() {
			if d.closed || d.loginSeq != seq || !d.modal.Peek() {
				go session.Close()
				return
			}
			d.starting = false
			d.session = session
			go a.watchDoubaoLogin(ctx, session, seq)
		})
	}()
}

// Only Cove-owned, regular PNG files in the login helper's private temp directory are accepted.
func loadDoubaoQR(path string) (ui.ImageSource, error) {
	dir := filepath.Dir(path)
	if filepath.Base(path) != "qr.png" || !strings.HasPrefix(filepath.Base(dir), "cove-doubao-qr-") {
		return nil, errors.New("invalid QR")
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return nil, err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil || filepath.Dir(realDir) != temp {
		return nil, errors.New("invalid QR directory")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 || info.Size() < 8 {
		return nil, errors.New("invalid QR")
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 2<<20 || len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, errors.New("invalid QR")
	}
	return ui.DecodeImage(data)
}
func (a *App) watchDoubaoLogin(ctx context.Context, session doubaoLoginSession, seq uint64) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	lastPath := ""
	for {
		status := session.Status()
		var image ui.ImageSource
		if status.State == agent.DoubaoLoginQR && status.QRPath != "" && status.QRPath != lastPath {
			image, _ = loadDoubaoQR(status.QRPath)
			lastPath = status.QRPath
		}
		finished := status.State == agent.DoubaoLoginSignedIn || status.State == agent.DoubaoLoginCancelled || status.State == agent.DoubaoLoginExpired || status.State == agent.DoubaoLoginFailed
		a.runOnUI(func() {
			d := &a.doubao
			if d.closed || d.loginSeq != seq || d.session != session {
				return
			}
			if !d.modal.Peek() {
				a.cancelDoubaoLogin()
				return
			}
			d.status = status
			d.status.QRPath = "" // Never retain the temporary path in UI state.
			if image != nil {
				d.image = image
			}
			if finished {
				d.session = nil
				d.image = nil
				if status.State == agent.DoubaoLoginSignedIn {
					d.auth = agent.DoubaoAuthStatus{State: agent.DoubaoAuthOK, UserID: status.UserID}
					d.checked = time.Now()
					a.refreshDoubaoModels()
					a.refreshDoubaoAuth(true, false)
				}
				go session.Close()
			}
		})
		if finished {
			return
		}
		select {
		case <-ticker.C:
		case <-session.Done():
		case <-ctx.Done():
			return
		}
	}
}
func (a *App) cancelDoubaoLogin() {
	d := &a.doubao
	d.loginSeq++
	d.starting = false
	d.image = nil
	if d.session != nil {
		session := d.session
		d.session = nil
		session.Cancel()
		go session.Close()
	}
	d.status = agent.DoubaoLoginStatus{State: agent.DoubaoLoginCancelled}
}

// Refresh waits for the previous login process to exit before creating another.
func (a *App) refreshDoubaoLogin() {
	d := &a.doubao
	if d.closed || d.starting {
		return
	}
	session := d.session
	d.session = nil
	d.loginSeq++
	seq := d.loginSeq
	d.image = nil
	d.starting = true
	d.status.State = agent.DoubaoLoginStarting
	if session != nil {
		session.Cancel()
	}
	go func() {
		if session != nil {
			session.Close()
		}
		a.runOnUI(func() {
			if d.closed || d.loginSeq != seq || !d.modal.Peek() {
				return
			}
			d.starting = false
			a.startDoubaoLogin()
		})
	}()
}
func (a *App) closeDoubaoAccount() {
	d := &a.doubao
	d.closed = true
	d.authSeq++
	session := d.session
	d.session = nil
	a.cancelDoubaoLogin()
	if session != nil {
		session.Close()
	}
}
func (a *App) blockStaleDoubao(t *Thread) bool {
	if t != nil && (t.doubaoStale || t.Provider == ProviderDoubao && a.doubao.changing) {
		a.toast(a.t("doubao.stale"))
		return true
	}
	return false
}
func (a *App) newDoubaoTab() {
	p := a.focusedPane()
	if p == nil {
		return
	}
	tab := a.openBlankTab(p)
	tab.NewProvider = ProviderDoubao
	tab.NewModelID = a.defaultModelIDFor(ProviderDoubao)
	tab.NewEffort = a.defaultEffortFor(ProviderDoubao)
	tab.NewMode = a.defaultModeFor(ProviderDoubao)
	a.Sync()
}
func (a *App) changeDoubaoAccount(switchAccount bool) {
	d := &a.doubao
	if d.closed || d.changing {
		return
	}
	a.cancelDoubaoLogin()
	d.modal.Set(false)
	d.changing = true
	d.authSeq++
	d.checking = false
	var ids []string
	var releases []<-chan struct{}
	for _, th := range a.Threads {
		if th == nil || th.Provider != ProviderDoubao {
			continue
		}
		th.doubaoStale = true
		if th.RunHandle != nil {
			releases = append(releases, th.RunHandle.Done())
		}
		th.cancelTurn()
		th.cancelPendingTUISync()
		if rel := th.closeAgentTUI(); rel != nil {
			releases = append(releases, rel)
		}
		a.closeBackgroundThread(th)
		ids = append(ids, th.ID)
	}
	a.markChat()
	logout := a.logoutDoubaoFunc
	if logout == nil {
		logout = agent.LogoutDoubao
	}
	ctx := a.lifecycleContext()
	closer, _ := a.Runner.(interface{ CloseThread(string) })
	path := a.CLIStatus[agent.ProviderDoubao].Path
	go func() {
		var err error
		for _, ch := range releases {
			select {
			case <-ch:
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
				err = errors.New("worker did not stop")
			}
			if err != nil {
				break
			}
		}
		if err == nil && closer != nil {
			for _, id := range ids {
				closer.CloseThread(id)
			}
		}
		if err == nil {
			logoutCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			err = logout(logoutCtx, resolveDoubaoBinary(path))
			cancel()
		}
		a.runOnUI(func() {
			if d.closed {
				return
			}
			d.changing = false
			if err != nil {
				a.toast(a.t("doubao.logoutFailed"))
				return
			}
			d.auth = agent.DoubaoAuthStatus{State: agent.DoubaoAuthFailed}
			d.checked = time.Time{}
			a.refreshDoubaoModels()
			if switchAccount {
				a.startDoubaoLogin()
			} else {
				a.refreshDoubaoAuth(true, false)
			}
		})
	}()
}
func (a *App) renderDoubaoAccount(pal components.Palette) {
	a.initDoubao()
	d := &a.doubao
	if d.checked.IsZero() && !d.checking && !d.closed {
		ui.Current().Post(func() { a.refreshDoubaoAuth(false, false) })
	}
	ui.Column().Key("doubao-account").Style(s.Padding(4, 0, 4, 44), s.Gap(8), s.Width(s.Fill)).Children(func() {
		label := a.t("doubao.unknown")
		if d.checking {
			label = a.t("doubao.checking")
		} else if d.auth.State == agent.DoubaoAuthOK {
			label = a.t("doubao.signedIn")
			if id := maskDoubaoID(d.auth.UserID); id != "" {
				label += " " + id
			}
		} else if d.auth.State == agent.DoubaoAuthFailed {
			label = a.t("doubao.signedOut")
		}
		ui.Text(label).Key("doubao-auth-status").Style(s.FontSize(12), s.TextColor(pal.TextSecondary))
		ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
			components.GhostButton(pal, a.t("doubao.refresh"), nil, pal.Text, false).Key("doubao-refresh-auth").OnClick(func() { a.refreshDoubaoAuth(true, true) })
			components.GhostButton(pal, a.t("doubao.login"), nil, pal.Text, false).Key("doubao-login").OnClick(a.startDoubaoLogin)
			if d.auth.State == agent.DoubaoAuthOK {
				components.GhostButton(pal, a.t("doubao.logout"), nil, pal.Text, false).Key("doubao-logout").OnClick(func() { d.confirmSwitch = false; d.confirm.Set(true) })
				components.GhostButton(pal, a.t("doubao.switch"), nil, pal.Text, false).Key("doubao-switch").OnClick(func() { d.confirmSwitch = true; d.confirm.Set(true) })
			}
		})
	})
}
func (a *App) renderDoubaoDialogs(pal components.Palette) {
	a.initDoubao()
	d := &a.doubao
	ui.Watch(d.modal.Get, func(now, before bool) {
		if before && !now {
			a.cancelDoubaoLogin()
		}
	})
	components.Modal(pal, d.modal, 380, a.t("doubao.login"), func() {
		ui.Dynamic(func() {
			_ = a.sig.overlayRev.Get()
			key := "doubao.starting"
			switch d.status.State {
			case agent.DoubaoLoginQR:
				key = "doubao.scan"
			case agent.DoubaoLoginExpired:
				key = "doubao.expired"
			case agent.DoubaoLoginFailed:
				key = "doubao.failed"
			case agent.DoubaoLoginCancelled:
				key = "doubao.cancelled"
			case agent.DoubaoLoginSignedIn:
				key = "doubao.signedIn"
			}
			ui.Text(a.t(key)).Style(s.FontSize(13), s.TextColor(pal.TextSecondary))
			if d.image != nil && d.status.State == agent.DoubaoLoginQR {
				src := d.image
				ui.Image(func() ui.ImageSource { return src }).Fit(ui.Contain).Key("doubao-qr-image").Style(s.Width(204), s.Height(204))
			}
			ui.Row().Style(s.Gap(8), s.Wrap(true)).Children(func() {
				components.SecondaryButton(pal, a.t("doubao.cancel"), nil).Key("doubao-cancel").OnClick(a.cancelDoubaoLogin)
				components.SecondaryButton(pal, a.t("doubao.refreshQR"), nil).Key("doubao-refresh-qr").OnClick(a.refreshDoubaoLogin)
				components.GhostButton(pal, a.t("doubao.close"), nil, pal.Text, false).Key("doubao-close").OnClick(func() { d.modal.Set(false); a.cancelDoubaoLogin() })
			})
		})
	})
	components.Modal(pal, d.confirm, 400, a.t("doubao.confirmTitle"), func() {
		ui.Text(a.t("doubao.confirmBody")).Style(s.FontSize(13), s.TextColor(pal.TextSecondary))
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			components.SecondaryButton(pal, a.t("doubao.cancel"), nil).Key("doubao-confirm-cancel").OnClick(func() { d.confirm.Set(false) })
			components.PrimaryButton(pal, a.t("doubao.confirm"), nil).Key("doubao-confirm-action").OnClick(func() { sw := d.confirmSwitch; d.confirm.Set(false); a.changeDoubaoAccount(sw) })
		})
	})
}
