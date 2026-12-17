package agent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

type DoubaoAuthState string

const (
	DoubaoAuthOK      DoubaoAuthState = "ok"
	DoubaoAuthFailed  DoubaoAuthState = "failed"
	DoubaoAuthUnknown DoubaoAuthState = "unknown"
)

type DoubaoAuthStatus struct {
	State  DoubaoAuthState
	Detail string
	UserID string
}

var doubaoUserID = regexp.MustCompile(`(?i)(?:用户\s*ID|user\s*ID)\s*[：:]\s*([0-9]+)`)

func parseDoubaoAuthStatus(text string) DoubaoAuthStatus {
	lower := strings.ToLower(text)
	status := DoubaoAuthStatus{State: DoubaoAuthUnknown, Detail: "Authentication status unknown"}
	if m := doubaoUserID.FindStringSubmatch(text); len(m) > 1 {
		status.UserID = m[1]
	}
	switch {
	case strings.Contains(lower, "conflict"), strings.Contains(lower, "timeout"), strings.Contains(lower, "timed out"), strings.Contains(text, "无法在线复核"), strings.Contains(text, "稍后重试"):
		return status
	case strings.Contains(text, "未登录"), strings.Contains(lower, "not logged in"), strings.Contains(lower, "logged out"), strings.Contains(lower, "expired"):
		status.State = DoubaoAuthFailed
		status.Detail = "Not signed in"
	case strings.Contains(text, "登录成功"), strings.Contains(text, "已通过验证"), strings.Contains(lower, "logged in"):
		status.State = DoubaoAuthOK
		status.Detail = "Signed in"
	}
	return status
}
func ProbeDoubaoAuth(ctx context.Context, binPath string, verify bool) DoubaoAuthStatus {
	if binPath == "" {
		var err error
		binPath, err = ResolveDoubaoBinary()
		if err != nil {
			return DoubaoAuthStatus{State: DoubaoAuthUnknown, Detail: "Doubao executable unavailable"}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{"auth", "status"}
	if verify {
		args = append(args, "--verify")
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = sanitizeDoubaoEnv(os.Environ())
	var out cappedDoubaoBuffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	status := parseDoubaoAuthStatus(out.String())
	if ctx.Err() != nil {
		return DoubaoAuthStatus{State: DoubaoAuthUnknown, Detail: "Authentication check timed out"}
	}
	if err != nil && status.State == DoubaoAuthOK {
		status.State = DoubaoAuthUnknown
		status.Detail = "Authentication check failed"
	}
	return status
}

type cappedDoubaoBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *cappedDoubaoBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if remain := 65536 - b.b.Len(); remain > 0 {
		if len(p) > remain {
			p = p[:remain]
		}
		_, _ = b.b.Write(p)
	}
	return n, nil
}
func (b *cappedDoubaoBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

type DoubaoLoginState string

const (
	DoubaoLoginStarting  DoubaoLoginState = "starting"
	DoubaoLoginQR        DoubaoLoginState = "qr"
	DoubaoLoginSignedIn  DoubaoLoginState = "signed-in"
	DoubaoLoginCancelled DoubaoLoginState = "cancelled"
	DoubaoLoginExpired   DoubaoLoginState = "expired"
	DoubaoLoginFailed    DoubaoLoginState = "failed"
)

type DoubaoLoginStatus struct {
	State     DoubaoLoginState
	Message   string
	QRPath    string
	UserID    string
	StartedAt time.Time
}
type DoubaoLoginProcess struct {
	mu        sync.Mutex
	status    DoubaoLoginStatus
	done      chan struct{}
	cancel    context.CancelFunc
	dir       string
	cancelled bool
}

var doubaoQRPath = regexp.MustCompile(`(?i)(?:[a-z]:[\\/]|/)[^\r\n"'<>]*?\.png`)

func StartDoubaoLogin(ctx context.Context, binPath string) (*DoubaoLoginProcess, error) {
	if binPath == "" {
		var err error
		binPath, err = ResolveDoubaoBinary()
		if err != nil {
			return nil, err
		}
	}
	dir, err := os.MkdirTemp("", "cove-doubao-qr-")
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	cmd := exec.CommandContext(runCtx, binPath, "login", "--qr=png")
	cmd.Env = sanitizeDoubaoEnv(os.Environ())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	p := &DoubaoLoginProcess{status: DoubaoLoginStatus{State: DoubaoLoginStarting, StartedAt: time.Now()}, done: make(chan struct{}), cancel: cancel, dir: dir}
	var wg sync.WaitGroup
	var output cappedDoubaoBuffer
	wg.Add(2)
	for _, r := range []io.Reader{stdout, stderr} {
		go func(r io.Reader) {
			defer wg.Done()
			scanner := bufio.NewScanner(io.LimitReader(r, 65536))
			scanner.Buffer(make([]byte, 4096), 65536)
			for scanner.Scan() {
				line := scanner.Text()
				_, _ = output.Write([]byte(line + "\n"))
				match := doubaoQRPath.FindString(line)
				if match == "" {
					continue
				}
				dest := filepath.Join(dir, "qr.png")
				if copyDoubaoQR(strings.TrimSpace(match), dest) == nil {
					p.mu.Lock()
					if p.status.State == DoubaoLoginStarting {
						p.status.State = DoubaoLoginQR
						p.status.QRPath = dest
					}
					p.mu.Unlock()
				}
			}
			// Continue draining after the capture limit so a noisy child cannot block.
			_, _ = io.Copy(io.Discard, r)
		}(r)
	}
	go func() {
		wg.Wait()
		err := cmd.Wait()
		state := DoubaoLoginFailed
		message := "Login failed"
		userID := ""
		if runCtx.Err() == context.DeadlineExceeded {
			state = DoubaoLoginExpired
			message = "Login expired"
		} else if runCtx.Err() != nil {
			state = DoubaoLoginCancelled
			message = "Login cancelled"
		} else if err != nil && (strings.Contains(strings.ToLower(output.String()), "expired") || strings.Contains(output.String(), "过期")) {
			state = DoubaoLoginExpired
			message = "Login expired"
		} else if err == nil {
			auth := ProbeDoubaoAuth(runCtx, binPath, true)
			if auth.State == DoubaoAuthOK {
				state = DoubaoLoginSignedIn
				message = "Signed in"
				userID = auth.UserID
			} else {
				message = "Login verification failed"
			}
		}
		p.mu.Lock()
		if p.cancelled {
			state = DoubaoLoginCancelled
			message = "Login cancelled"
		}
		p.status.State = state
		p.status.Message = message
		p.status.UserID = userID
		p.status.QRPath = ""
		_ = os.RemoveAll(p.dir)
		p.mu.Unlock()
		cancel()
		close(p.done)
	}()
	return p, nil
}
func copyDoubaoQR(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 || info.Size() < 8 {
		return fmt.Errorf("invalid QR image")
	}
	data, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(data) > 2<<20 || !bytes.HasPrefix(data, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return fmt.Errorf("invalid QR image")
	}
	return os.WriteFile(dst, data, 0600)
}
func (p *DoubaoLoginProcess) Status() DoubaoLoginStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}
func (p *DoubaoLoginProcess) Done() <-chan struct{}   { return p.done }
func (p *DoubaoLoginProcess) Wait() DoubaoLoginStatus { <-p.done; return p.Status() }
func (p *DoubaoLoginProcess) Cancel()                 { p.mu.Lock(); p.cancelled = true; p.mu.Unlock(); p.cancel() }
func (p *DoubaoLoginProcess) Close()                  { p.Cancel(); <-p.done; _ = os.RemoveAll(p.dir) }
func LogoutDoubao(ctx context.Context, binPath string) error {
	if binPath == "" {
		var err error
		binPath, err = ResolveDoubaoBinary()
		if err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, binPath, "logout")
	cmd.Env = sanitizeDoubaoEnv(os.Environ())
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("doubao logout failed: %w", err)
	}
	return nil
}
