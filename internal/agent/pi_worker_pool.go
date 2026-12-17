package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type piStart struct {
	done   chan struct{}
	w      *piWorker
	err    error
	thread string
	cancel context.CancelFunc
}
type piLease struct{ start, until time.Time }
type piWorkerPool struct {
	mu      sync.Mutex
	workers map[string]*piWorker
	starts  map[string]*piStart
	closed  bool
	leases  map[string]piLease
}

func newPiWorkerPool() *piWorkerPool {
	return &piWorkerPool{workers: map[string]*piWorker{}, starts: map[string]*piStart{}, leases: map[string]piLease{}}
}
func piKey(bin string, req RunRequest) string {
	dir, _ := filepath.Abs(req.WorktreePath)
	if p, e := filepath.EvalSymlinks(dir); e == nil {
		dir = p
	}
	h := sha256.New()
	// Model and thinking level are runtime-switchable through set_model /
	// set_thinking_level; keeping them in the key would spawn a new worker
	// (and pay Pi's multi-second startup) on every switch. External config
	// changes still invalidate the worker through the file fingerprint below.
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%v", bin, dir, req.ThreadID, req.SessionCacheGeneration, req.environ())
	if req.wsl != nil && req.wsl.cli != nil {
		fmt.Fprintf(h, "\x00%s\x00%s\x00%s\x00%s\x00%s", req.wsl.cli.launcher, req.wsl.cli.distro, req.wsl.cli.pathEnv, req.wsl.cli.home, req.wsl.hostDir)
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{bin, filepath.Join(home, ".pi/agent/settings.json"), filepath.Join(home, ".pi/agent/mcp.json"), filepath.Join(home, ".pi/agent/models.json"), filepath.Join(home, ".pi/agent/trust.json"), filepath.Join(dir, ".pi/settings.json"), filepath.Join(dir, ".pi/mcp.json")} {
		if st, e := os.Stat(p); e == nil {
			fmt.Fprintf(h, "%s:%d:%d", p, st.Size(), st.ModTime().UnixNano())
		}
	}
	return fmt.Sprintf("%x\x00%s", h.Sum(nil), req.SessionID)
}
func (p *piWorkerPool) acquire(ctx context.Context, bin string, req RunRequest) (*piWorker, error) {
	key := piKey(bin, req)
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, fmt.Errorf("Pi pool closed")
		}
		w := p.workers[key]
		if w == nil && req.SessionID != "" && req.ThreadID != "" {
			initial := req
			initial.SessionID = ""
			candidate := p.workers[piKey(bin, initial)]
			if candidate != nil && candidate.sessionID == req.SessionID {
				w = candidate
			}
		}
		if w != nil && w.alive() {
			if w.transitioning {
				p.mu.Unlock()
				return nil, fmt.Errorf("Pi session identity is changing")
			}
			w.busy++
			w.last = time.Now()
			if w.timer != nil {
				w.timer.Stop()
				w.timer = nil
			}
			p.mu.Unlock()
			return w, nil
		}
		baseKey, _, _ := strings.Cut(key, "\x00")
		for _, current := range p.workers {
			if current.transitioning && (current.baseKey == baseKey || (req.ThreadID != "" && current.thread == req.ThreadID)) {
				p.mu.Unlock()
				return nil, fmt.Errorf("Pi session identity is changing")
			}
		}
		if start := p.starts[key]; start != nil {
			p.mu.Unlock()
			select {
			case <-start.done:
				if start.err != nil {
					return nil, start.err
				}
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		startCtx, stopStart := context.WithCancel(ctx)
		s := &piStart{done: make(chan struct{}), thread: req.ThreadID, cancel: stopStart}
		p.starts[key] = s
		p.mu.Unlock()
		w, err := spawnPiWorker(p, key, bin, req)
		if err == nil {
			p.mu.Lock()
			s.w = w
			p.mu.Unlock()
			handshake, cancel := context.WithTimeout(startCtx, piDuration("COVE_PI_START_TIMEOUT_MS", 10*time.Second))
			var raw []byte
			raw, err = w.call(handshake, "get_state", nil)
			if err == nil {
				if state, decodeErr := decodePiState(raw); decodeErr == nil {
					w.sessionID = state.SessionID
				}
			}
			cancel()
			if err != nil {
				go w.close()
			}
		}
		p.mu.Lock()
		delete(p.starts, key)
		if err == nil && startCtx.Err() != nil {
			err = startCtx.Err()
			go w.close()
		}
		stopStart()
		if err == nil && req.ThreadID != "" {
			for _, old := range p.workers {
				if old.thread == req.ThreadID && old.busy > 0 {
					err = fmt.Errorf("Pi thread is busy with another session or configuration")
					break
				}
			}
			if err != nil {
				go w.close()
			} else {
				for oldKey, old := range p.workers {
					if old.thread == req.ThreadID {
						delete(p.workers, oldKey)
						if old.timer != nil {
							old.timer.Stop()
							old.timer = nil
						}
						go old.close()
					}
				}
			}
		}
		if err == nil && !p.closed && w.alive() {
			w.busy = 1
			w.last = time.Now()
			if lease := p.leases[req.ThreadID]; lease.until.After(time.Now()) {
				w.leaseUntil = lease.until
				w.leaseStart = lease.start
			}
			p.workers[key] = w
			s.w = w
		} else if err == nil {
			err = fmt.Errorf("Pi pool closed or worker exited")
			go w.close()
		}
		s.err = err
		close(s.done)
		p.mu.Unlock()
		if err != nil {
			return nil, err
		}
		p.evict(w)
		return w, nil
	}
}

// beginTransition excludes every other borrower until the identity change is
// observed and the registry has been rebound (or the worker discarded).
func (p *piWorkerPool) beginTransition(w *piWorker) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.workers[w.key] != w || !w.alive() {
		return fmt.Errorf("Pi worker is no longer available")
	}
	if w.transitioning || w.busy != 1 {
		return fmt.Errorf("Pi session is busy")
	}
	w.transitioning = true
	return nil
}

func (p *piWorkerPool) rebind(w *piWorker, sessionID string) error {
	if sessionID == "" {
		return fmt.Errorf("Pi returned an empty session ID after switching sessions")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.workers[w.key] != w || !w.transitioning || !w.alive() {
		return fmt.Errorf("Pi worker closed during session switch")
	}
	req := w.request
	req.SessionID = sessionID
	key := w.baseKey + "\x00" + sessionID
	if other := p.workers[key]; other != nil && other != w {
		return fmt.Errorf("Pi session already has another worker")
	}
	delete(p.workers, w.key)
	w.key, w.sessionID, w.request = key, sessionID, req
	w.transitioning = false
	p.workers[key] = w
	return nil
}

func (p *piWorkerPool) release(w *piWorker) {
	p.mu.Lock()
	if p.workers[w.key] != w {
		p.mu.Unlock()
		return
	}
	if w.busy > 0 {
		w.busy--
	}
	w.last = time.Now()
	p.scheduleLocked(w)
	p.mu.Unlock()
	p.evict(w)
}
func (p *piWorkerPool) scheduleLocked(w *piWorker) {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	ttl := piDuration("COVE_PI_IDLE_TIMEOUT_MS", 45*time.Second)
	if ttl == 0 || w.busy > 0 {
		return
	}
	delay := time.Until(w.last.Add(ttl))
	if lease := time.Until(w.leaseUntil); lease > delay {
		delay = lease
	}
	if delay < 0 {
		delay = 0
	}
	w.timer = time.AfterFunc(delay, func() {
		p.mu.Lock()
		if p.workers[w.key] != w {
			p.mu.Unlock()
			return
		}
		if w.busy > 0 || time.Now().Before(w.leaseUntil) || time.Since(w.last) < ttl {
			p.scheduleLocked(w)
			p.mu.Unlock()
			return
		}
		delete(p.workers, w.key)
		w.timer = nil
		p.mu.Unlock()
		go w.close()
	})
}
func (p *piWorkerPool) remove(w *piWorker) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.workers[w.key] == w {
		delete(p.workers, w.key)
	}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	p.mu.Unlock()
}
func (p *piWorkerPool) evict(keep *piWorker) {
	max := 2
	if s := os.Getenv("COVE_PI_MAX_WARM"); s != "" {
		if n, e := strconv.Atoi(s); e == nil && n >= 0 {
			max = n
		}
	}
	if max == 0 {
		return
	}
	for {
		p.mu.Lock()
		var oldest *piWorker
		count := 0
		for _, w := range p.workers {
			if w.busy == 0 {
				count++
				if w != keep && time.Now().After(w.leaseUntil) && (oldest == nil || w.last.Before(oldest.last)) {
					oldest = w
				}
			}
		}
		if count <= max || oldest == nil {
			p.mu.Unlock()
			return
		}
		delete(p.workers, oldest.key)
		if oldest.timer != nil {
			oldest.timer.Stop()
			oldest.timer = nil
		}
		p.mu.Unlock()
		go oldest.close()
	}
}
func (p *piWorkerPool) closeThread(id string) {
	if p == nil || strings.TrimSpace(id) == "" {
		return
	}
	p.mu.Lock()
	var all []*piWorker
	for _, start := range p.starts {
		if start.thread == id {
			start.cancel()
		}
	}
	delete(p.leases, id)
	for k, w := range p.workers {
		if w.thread == id {
			delete(p.workers, k)
			if w.timer != nil {
				w.timer.Stop()
				w.timer = nil
			}
			all = append(all, w)
		}
	}
	p.mu.Unlock()
	for _, w := range all {
		go w.close()
	}
}
func (p *piWorkerPool) closeAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	var starts []*piStart
	for _, start := range p.starts {
		start.cancel()
		starts = append(starts, start)
	}
	var all []*piWorker
	for k, w := range p.workers {
		delete(p.workers, k)
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
		all = append(all, w)
	}
	p.mu.Unlock()
	for _, start := range starts {
		<-start.done
		if start.w != nil {
			all = append(all, start.w)
		}
	}
	var wg sync.WaitGroup
	for _, w := range all {
		wg.Add(1)
		go func(w *piWorker) { defer wg.Done(); w.close() }(w)
	}
	wg.Wait()
}
func (p *piWorkerPool) touch(ref PiSessionRef) {
	if p == nil {
		return
	}
	p.mu.Lock()
	for _, w := range p.workers {
		if w.thread == ref.ThreadID && ref.ThreadID != "" {
			w.last = time.Now()
			p.scheduleLocked(w)
		}
	}
	p.mu.Unlock()
}
func (p *piWorkerPool) lease(id string, active bool) {
	if p == nil || id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	lease := p.leases[id]
	if active {
		if lease.start.IsZero() {
			lease.start = now
		}
		if now.Sub(lease.start) < 30*time.Minute {
			lease.until = now.Add(45 * time.Second)
		}
		p.leases[id] = lease
	} else {
		delete(p.leases, id)
		lease = piLease{}
	}
	for _, w := range p.workers {
		if w.thread != id {
			continue
		}
		w.leaseUntil = lease.until
		w.leaseStart = lease.start
		p.scheduleLocked(w)
	}
}
