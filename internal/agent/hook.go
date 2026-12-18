package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	hookMaxBodyBytes = 1 << 20
	hookMaxPending   = 64
	hookMaxPerGrant  = 2
	hookDefaultTTL   = time.Hour
	hookApprovalTTL  = 5 * time.Minute
)

// HookEvent is emitted by HookServer when a local agent invokes Cove's
// loopback hook endpoint (PreToolUse, Notification, or Stop).
type HookEvent struct {
	ThreadID     string
	RunID        string
	EventName    string // "PreToolUse", "Notification", "Stop"
	SessionID    string
	SessionToken string
	ToolName     string
	Command      string
	Message      string
	ApprovalID   string
	Blocking     bool
	ToolInput    json.RawMessage
	InputDigest  string
}

// HookEndpoint is a per-run capability URL and bearer token. Token must never
// be serialized, logged, or placed in a URL.
type HookEndpoint struct {
	URL   string
	Token string
}

type hookGrant struct {
	id        string
	threadID  string
	runID     string
	tokenHash [32]byte
	expiresAt time.Time
	pending   int
}

type pendingApproval struct {
	id       string
	grantID  string
	threadID string
	runID    string
	decision chan bool
	timer    *time.Timer
	resolved bool
}

// HookServer listens on 127.0.0.1 for capability-authenticated local CLI agent
// hook callbacks and supports both fire-and-forget notifications and blocking
// PreToolUse approval decisions (?wait=1).
type HookServer struct {
	ln     net.Listener
	srv    *http.Server
	addr   string
	onHook func(HookEvent)

	mu          sync.Mutex
	seq         int
	prefix      string
	grants      map[string]*hookGrant
	pending     map[string]*pendingApproval
	maxPending  int
	approvalTTL time.Duration
	closed      bool
}

// StartHookServer binds 127.0.0.1:<port> (falling back to an ephemeral port if
// port is busy or empty) and begins serving hook POST callbacks.
func StartHookServer(port string, onHook func(HookEvent)) (*HookServer, error) {
	bind := "127.0.0.1:" + strings.TrimSpace(port)
	if strings.TrimSpace(port) == "" {
		bind = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", bind)
	if err != nil {
		// Fall back to any free loopback port so multiple Cove instances never crash.
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
	}

	hs := &HookServer{
		ln:          ln,
		addr:        ln.Addr().String(),
		onHook:      onHook,
		grants:      map[string]*hookGrant{},
		pending:     map[string]*pendingApproval{},
		maxPending:  hookMaxPending,
		approvalTTL: hookApprovalTTL,
	}
	if prefix, err := randomHookString(12); err == nil {
		hs.prefix = prefix
	} else {
		hs.prefix = "hook"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/hook/", hs.handleHook)

	hs.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = hs.srv.Serve(ln)
	}()
	return hs, nil
}

// BaseURL returns the base loopback URL (e.g. "http://127.0.0.1:54912").
func (s *HookServer) BaseURL() string {
	if s == nil {
		return ""
	}
	return "http://" + s.addr
}

// Issue creates a capability grant bound to threadID/runID. The returned token
// is only stored as a hash on the server and must be supplied via
// X-Cove-Hook-Token or Authorization: Bearer.
func (s *HookServer) Issue(threadID, runID string, ttl time.Duration) (HookEndpoint, error) {
	if s == nil {
		return HookEndpoint{}, errors.New("hook server unavailable")
	}
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return HookEndpoint{}, errors.New("hook grant requires thread id")
	}
	if ttl <= 0 {
		ttl = hookDefaultTTL
	}
	routeID, err := randomHookString(18)
	if err != nil {
		return HookEndpoint{}, err
	}
	token, err := randomHookString(32)
	if err != nil {
		return HookEndpoint{}, err
	}
	now := time.Now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return HookEndpoint{}, errors.New("hook server closed")
	}
	s.pruneGrantsLocked(now)
	if _, exists := s.grants[routeID]; exists {
		s.mu.Unlock()
		return HookEndpoint{}, errors.New("hook route collision")
	}
	s.grants[routeID] = &hookGrant{
		id:        routeID,
		threadID:  threadID,
		runID:     runID,
		tokenHash: sha256.Sum256([]byte(token)),
		expiresAt: now.Add(ttl),
	}
	s.mu.Unlock()
	return HookEndpoint{
		URL:   fmt.Sprintf("http://%s/hook/%s", s.addr, routeID),
		Token: token,
	}, nil
}

// Revoke invalidates all grants issued for runID and denies pending approvals.
func (s *HookServer) Revoke(runID string) {
	if s == nil || runID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeLocked(func(g *hookGrant) bool { return g.runID == runID })
}

// RevokeThread invalidates all grants issued for threadID and denies pending approvals.
func (s *HookServer) RevokeThread(threadID string) {
	if s == nil || threadID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeLocked(func(g *hookGrant) bool { return g.threadID == threadID })
}

// ResolveApproval unblocks a waiting PreToolUse hook request with approve/deny.
func (s *HookServer) ResolveApproval(approvalID string, approved bool) bool {
	if s == nil || approvalID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.finishPendingLocked(approvalID, approved)
}

// Close shuts down the loopback hook server and denies all pending hooks.
func (s *HookServer) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.closed = true
	ids := make([]string, 0, len(s.pending))
	for id := range s.pending {
		ids = append(ids, id)
	}
	for _, id := range ids {
		s.finishPendingLocked(id, false)
	}
	s.grants = map[string]*hookGrant{}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.srv.Shutdown(ctx)
}

func (s *HookServer) pruneGrantsLocked(now time.Time) {
	for id, g := range s.grants {
		if g == nil || !now.Before(g.expiresAt) {
			delete(s.grants, id)
		}
	}
}

func (s *HookServer) revokeLocked(match func(*hookGrant) bool) {
	revoked := map[string]bool{}
	for id, g := range s.grants {
		if g != nil && match(g) {
			revoked[id] = true
			delete(s.grants, id)
		}
	}
	if len(revoked) == 0 {
		return
	}
	ids := make([]string, 0, len(s.pending))
	for id, p := range s.pending {
		if revoked[p.grantID] {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		s.finishPendingLocked(id, false)
	}
}

func (s *HookServer) finishPendingLocked(approvalID string, approved bool) bool {
	p, ok := s.pending[approvalID]
	if !ok || p == nil || p.resolved {
		return false
	}
	p.resolved = true
	delete(s.pending, approvalID)
	if p.timer != nil {
		p.timer.Stop()
	}
	if g := s.grants[p.grantID]; g != nil && g.pending > 0 {
		g.pending--
	}
	select {
	case p.decision <- approved:
	default:
	}
	return true
}

type hookPayload struct {
	HookEventName string          `json:"hook_event_name"`
	Event         string          `json:"event"`
	SessionID     string          `json:"session_id"`
	ToolName      string          `json:"tool_name"`
	Command       string          `json:"command"`
	Message       string          `json:"message"`
	ToolInput     json.RawMessage `json:"tool_input"`
}

func (s *HookServer) handleHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	routeID := strings.TrimPrefix(r.URL.Path, "/hook/")
	if routeID == "" || strings.Contains(routeID, "/") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	// Host/Origin checks reject browser cross-site and DNS rebinding attempts.
	if !strings.EqualFold(r.Host, s.addr) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if origin != "http://"+s.addr {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
	}
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" && site != "same-origin" && site != "none" {
		http.Error(w, "forbidden fetch site", http.StatusForbidden)
		return
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}

	token := strings.TrimSpace(r.Header.Get("X-Cove-Hook-Token"))
	if token == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			token = strings.TrimSpace(auth[len("Bearer "):])
		}
	}
	if token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	now := time.Now()
	s.mu.Lock()
	grant := s.grants[routeID]
	if grant == nil || !now.Before(grant.expiresAt) {
		if grant != nil {
			delete(s.grants, routeID)
		}
		s.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	sum := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(grant.tokenHash[:], sum[:]) != 1 {
		s.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	threadID, runID := grant.threadID, grant.runID
	grantID := grant.id
	s.mu.Unlock()

	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hookMaxBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "read failed", http.StatusBadRequest)
		}
		return
	}

	validated, err := validateHookPayload(body, r.URL.Query().Get("wait"))
	if err != nil {
		http.Error(w, "invalid hook payload: "+err.Error(), http.StatusBadRequest)
		return
	}
	evName := validated.event
	blocking := r.URL.Query().Get("wait") == "1"

	apID := ""
	var p *pendingApproval
	if blocking {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			http.Error(w, "server closed", http.StatusServiceUnavailable)
			return
		}
		if len(s.pending) >= s.maxPending {
			s.mu.Unlock()
			http.Error(w, "too many pending approvals", http.StatusTooManyRequests)
			return
		}
		g := s.grants[grantID]
		if g == nil || !time.Now().Before(g.expiresAt) {
			s.mu.Unlock()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if g.pending >= hookMaxPerGrant {
			s.mu.Unlock()
			http.Error(w, "too many pending approvals for grant", http.StatusTooManyRequests)
			return
		}
		s.seq++
		apID = fmt.Sprintf("hook-ap-%s-%d", s.prefix, s.seq)
		decision := make(chan bool, 1)
		p = &pendingApproval{
			id:       apID,
			grantID:  grantID,
			threadID: threadID,
			runID:    runID,
			decision: decision,
		}
		p.timer = time.AfterFunc(s.approvalTTL, func() {
			s.mu.Lock()
			s.finishPendingLocked(apID, false)
			s.mu.Unlock()
		})
		s.pending[apID] = p
		g.pending++
		onHook := s.onHook
		s.mu.Unlock()

		if onHook == nil {
			s.mu.Lock()
			s.finishPendingLocked(apID, false)
			s.mu.Unlock()
		} else {
			onHook(HookEvent{
				ThreadID:     threadID,
				RunID:        runID,
				EventName:    evName,
				SessionID:    validated.payload.SessionID,
				SessionToken: r.Header.Get("X-Cove-Tui-Token"),
				ToolName:     validated.payload.ToolName,
				Command:      validated.command,
				Message:      validated.payload.Message,
				ApprovalID:   apID,
				Blocking:     true,
				ToolInput:    append(json.RawMessage(nil), validated.payload.ToolInput...),
				InputDigest:  validated.inputDigest,
			})
		}

		w.Header().Set("Content-Type", "application/json")
		select {
		case approved := <-decision:
			if approved {
				_, _ = w.Write([]byte(`{"decision":"approve"}`))
			} else {
				_, _ = w.Write([]byte(`{"decision":"deny"}`))
			}
		case <-r.Context().Done():
			s.mu.Lock()
			s.finishPendingLocked(apID, false)
			s.mu.Unlock()
			_, _ = w.Write([]byte(`{"decision":"deny"}`))
		}
		return
	}

	if s.onHook != nil {
		s.onHook(HookEvent{
			ThreadID:     threadID,
			RunID:        runID,
			EventName:    evName,
			SessionID:    validated.payload.SessionID,
			SessionToken: r.Header.Get("X-Cove-Tui-Token"),
			ToolName:     validated.payload.ToolName,
			Command:      validated.command,
			Message:      validated.payload.Message,
			ToolInput:    append(json.RawMessage(nil), validated.payload.ToolInput...),
			InputDigest:  validated.inputDigest,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"accepted":true}`))
}

func randomHookString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
