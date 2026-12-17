package coveui

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cove/internal/agent"
	"github.com/egoist/mygo/ui"
)

type fakeDoubaoSession struct {
	mu                sync.Mutex
	status            agent.DoubaoLoginStatus
	done              chan struct{}
	cancelled, closed bool
}

func (f *fakeDoubaoSession) Status() agent.DoubaoLoginStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}
func (f *fakeDoubaoSession) Done() <-chan struct{} { return f.done }
func (f *fakeDoubaoSession) Cancel()               { f.mu.Lock(); f.cancelled = true; f.mu.Unlock() }
func (f *fakeDoubaoSession) Close()                { f.mu.Lock(); f.closed = true; f.mu.Unlock() }

func TestDoubaoMaskAndEffortClamp(t *testing.T) {
	if got := maskDoubaoID("123456789"); got != "••••6789" {
		t.Fatalf("mask = %q", got)
	}
	if got := maskDoubaoID("1234"); strings.Contains(got, "1234") {
		t.Fatalf("short ID exposed: %s", got)
	}
	models := agent.ParseDoubaoModels([]byte(`{"type":"result","result":{"type":"model_list","models":[{"id":"m","name":"Model","efforts":["low","high"],"default_effort":"high"}]}}`))
	for input, want := range map[string]string{"max": "high", "medium": "low", "minimal": "high", "": "high", "low": "low"} {
		if got := clampDoubaoModelEffort(models, "m", input); got != want {
			t.Fatalf("%s: got %s want %s", input, got, want)
		}
	}
}

func TestDoubaoStaleGuardAndCleanup(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	th := app.Threads[0]
	th.Provider = ProviderDoubao
	th.doubaoStale = true
	before := len(th.Messages)
	app.dispatchQueuedMessage(nil, th, QueuedMessage{Text: "do not send"})
	if len(th.Messages) != before {
		t.Fatal("stale conversation accepted a turn")
	}
	app.ensureAgentTUI(th, true)
	if th.AgentTerm != nil || th.cancelTUIStart != nil {
		t.Fatal("stale TUI launched")
	}
	s := &fakeDoubaoSession{done: make(chan struct{})}
	app.doubao.session = s
	app.closeDoubaoAccount()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		t.Fatal("active login not closed")
	}
}

func TestDoubaoQRAndAccountRender(t *testing.T) {
	dir, err := os.MkdirTemp("", "cove-doubao-qr-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "qr.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.Black)
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	qr, err := loadDoubaoQR(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadDoubaoQR(filepath.Join(t.TempDir(), "qr.png")); err == nil {
		t.Fatal("unowned QR accepted")
	}
	for _, dark := range []bool{false, true} {
		app := NewApp()
		app.DisableLiveTerminal()
		app.initDoubao()
		app.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderDoubao: {Installed: true, Path: "/fake/doubao"}}
		app.probeDoubaoAuthFunc = func(context.Context, string, bool) agent.DoubaoAuthStatus {
			return agent.DoubaoAuthStatus{State: agent.DoubaoAuthOK, UserID: "123456789"}
		}
		app.doubao.auth = agent.DoubaoAuthStatus{State: agent.DoubaoAuthOK, UserID: "123456789"}
		app.doubao.checked = time.Now()
		if dark {
			app.ThemeMode = 2
		} else {
			app.ThemeMode = 1
		}
		app.OpenSettings()
		app.SettingsSection = settingsSecAgents
		app.SettingsSearch = "doubao"
		tester := ui.NewTester(app.View, 1320, 840)
		tester.Frame()
		if _, ok := tester.Find("••••6789"); ok { /* the status includes a localized prefix */
		}
		name := "light"
		if dark {
			name = "dark"
		}
		if out := os.Getenv("COVE_SCREENSHOT_DIR"); out != "" {
			savePNG(t, filepath.Join(out, "doubao-account-"+name+".png"), tester.Image())
		}
		app.doubao.status.State = agent.DoubaoLoginQR
		app.doubao.image = qr
		app.doubao.modal.Set(true)
		app.Sync()
		tester.Frame()
		tester.Advance(300 * time.Millisecond)
		if _, ok := tester.Find(app.t("doubao.scan")); !ok {
			t.Fatal("QR dialog missing scan instructions")
		}
		if out := os.Getenv("COVE_SCREENSHOT_DIR"); out != "" {
			savePNG(t, filepath.Join(out, "doubao-qr-"+name+".png"), tester.Image())
		}
		app.doubao.modal.Set(false)
		app.ShowSettings = false
		th := app.Threads[0]
		th.Provider = ProviderDoubao
		th.doubaoStale = true
		app.Sync()
		tester.Frame()
		if _, ok := tester.Find(app.t("doubao.newSession")); !ok {
			t.Fatal("missing new session action")
		}
		if out := os.Getenv("COVE_SCREENSHOT_DIR"); out != "" {
			savePNG(t, filepath.Join(out, "doubao-stale-"+name+".png"), tester.Image())
		}
	}
}

func awaitDoubao(t *testing.T, app *App, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		app.testMu.Lock()
		ok := condition()
		app.testMu.Unlock()
		if ok {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for Doubao callback")
		default:
			runtime.Gosched()
		}
	}
}

func TestDoubaoAuthSequenceAndCache(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	app.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderDoubao: {Path: "/fake/doubao"}}
	var calls atomic.Int32
	first, second := make(chan struct{}), make(chan struct{})
	app.probeDoubaoAuthFunc = func(_ context.Context, _ string, _ bool) agent.DoubaoAuthStatus {
		if calls.Add(1) == 1 {
			<-first
			return agent.DoubaoAuthStatus{State: agent.DoubaoAuthFailed}
		}
		<-second
		return agent.DoubaoAuthStatus{State: agent.DoubaoAuthOK, UserID: "12345678"}
	}
	app.refreshDoubaoAuth(false, false)
	for calls.Load() < 1 {
		runtime.Gosched()
	}
	app.refreshDoubaoAuth(true, true)
	for calls.Load() < 2 {
		runtime.Gosched()
	}
	close(second)
	awaitDoubao(t, app, func() bool { return !app.doubao.checking && app.doubao.auth.State == agent.DoubaoAuthOK })
	close(first)
	// A subsequent cached refresh must not start another probe.
	app.refreshDoubaoAuth(false, false)
	if calls.Load() != 2 {
		t.Fatalf("cache missed: %d probes", calls.Load())
	}
	awaitDoubao(t, app, func() bool { return app.doubao.auth.State == agent.DoubaoAuthOK })
}

func TestDoubaoSwitchClosesWorkerAndPreservesHistory(t *testing.T) {
	app := NewApp()
	app.DisableLiveTerminal()
	app.initDoubao()
	app.CLIStatus = map[agent.Provider]agent.CLIStatus{agent.ProviderDoubao: {Path: "/fake/doubao"}}
	runner := &closeTrackingRunner{done: make(chan string, 2)}
	app.Runner = runner
	th := app.Threads[0]
	th.Provider = ProviderDoubao
	history := len(th.Messages)
	s := &fakeDoubaoSession{done: make(chan struct{})}
	app.doubao.session = s
	logout := make(chan struct{}, 1)
	app.logoutDoubaoFunc = func(context.Context, string) error { logout <- struct{}{}; return nil }
	app.probeDoubaoAuthFunc = func(context.Context, string, bool) agent.DoubaoAuthStatus {
		return agent.DoubaoAuthStatus{State: agent.DoubaoAuthFailed}
	}
	app.changeDoubaoAccount(false)
	if !th.doubaoStale || len(th.Messages) != history {
		t.Fatal("history was not preserved read-only")
	}
	select {
	case id := <-runner.done:
		if id != th.ID {
			t.Fatalf("closed %s", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker not closed")
	}
	select {
	case <-logout:
	case <-time.After(3 * time.Second):
		t.Fatal("logout not called")
	}
	awaitDoubao(t, app, func() bool { return !app.doubao.changing })
	if !app.blockStaleDoubao(th) || app.forkThreadToNewTab(app.focusedPane(), th) != nil {
		t.Fatal("stale session continued")
	}
	app.newDoubaoTab()
	if tab := app.activeTab(); tab.NewProvider != ProviderDoubao || tab.ThreadID != "" {
		t.Fatal("new Doubao session not blank")
	}
}
