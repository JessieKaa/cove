package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type piResponse struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}
type piWorker struct {
	cmd           *agentProcess
	stdin         io.WriteCloser
	writeMu       sync.Mutex
	mu            sync.Mutex
	pending       map[string]chan piResponse
	sink          func(string)
	running       bool
	stderr        []string
	done          chan struct{}
	exited        chan struct{}
	seq           atomic.Uint64
	closeOnce     sync.Once
	pool          *piWorkerPool
	key, thread   string
	baseKey       string
	request       RunRequest
	sessionID     string
	transitioning bool
	// The pool lock protects the following fields.
	last       time.Time
	busy       int
	leaseUntil time.Time
	leaseStart time.Time
	timer      *time.Timer
}

func spawnPiWorker(pool *piWorkerPool, key, bin string, req RunRequest) (*piWorker, error) {
	cmd, err := newCLIProcess(req, bin, buildPiArgs(req, true), nil)
	if err != nil {
		return nil, err
	}
	cmd.statsLabels.Kind = "worker"
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		return nil, err
	}
	w := &piWorker{cmd: cmd, stdin: in, pending: map[string]chan piResponse{}, done: make(chan struct{}), exited: make(chan struct{}), pool: pool, key: key, thread: req.ThreadID, baseKey: key[:strings.IndexByte(key, 0)], request: req, last: time.Now()}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer func() { close(w.done); pool.remove(w); go w.close() }()
		scanLinesWithLimit(out, 24*1024*1024, func(line string) {
			var msg piResponse
			if json.Unmarshal([]byte(line), &msg) != nil {
				return
			}
			if msg.Type == "response" {
				w.mu.Lock()
				ch := w.pending[msg.ID]
				w.mu.Unlock()
				if ch != nil {
					select {
					case ch <- msg:
					default:
					}
				}
				return
			}
			w.mu.Lock()
			sink := w.sink
			w.mu.Unlock()
			if sink != nil {
				sink(line)
			} else if msg.Type == "extension_ui_request" {
				handlePiDialog(context.Background(), piLockedWriter{w}, []byte(line), nil)
			}
		}, func(err error) { w.log(err.Error()) })
	}()
	go func() {
		defer wg.Done()
		scanLines(stderr, func(line string) { w.log(line) }, func(err error) { w.log(err.Error()) })
	}()
	go func() { wg.Wait(); _ = cmd.Wait(); close(w.exited); pool.remove(w) }()
	return w, nil
}

type piLockedWriter struct{ w *piWorker }

func (p piLockedWriter) Write(b []byte) (int, error) {
	p.w.writeMu.Lock()
	defer p.w.writeMu.Unlock()
	return p.w.stdin.Write(b)
}
func (w *piWorker) log(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.stderr) < 20 {
		w.stderr = append(w.stderr, truncateLine(s, 500))
	}
}
func (w *piWorker) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = piLockedWriter{w}.Write(b)
	return err
}
func (w *piWorker) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := fmt.Sprintf("cove-%d", w.seq.Add(1))
	ch := make(chan piResponse, 1)
	w.mu.Lock()
	w.pending[id] = ch
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.pending, id); w.mu.Unlock() }()
	data := make(map[string]any, len(params)+2)
	for k, v := range params {
		data[k] = v
	}
	data["type"] = method
	data["id"] = id
	if err := w.write(data); err != nil {
		return nil, err
	}
	decode := func(r piResponse) (json.RawMessage, error) {
		if !r.Success {
			return nil, fmt.Errorf("Pi %s: %s", method, firstNonEmpty(r.Error, "command failed"))
		}
		return r.Data, nil
	}
	select {
	case r := <-ch:
		return decode(r)
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-w.done:
		select {
		case r := <-ch:
			return decode(r)
		default:
		}
		w.mu.Lock()
		s := summarizeStderr(w.stderr)
		w.mu.Unlock()
		return nil, fmt.Errorf("Pi exited before replying to %s: %s", method, s)
	}
}
func (w *piWorker) close() {
	w.closeOnce.Do(func() {
		w.pool.remove(w)
		// Closing stdin and signalling permits Pi to dispose its extensions. A bounded
		// wait followed by process-group kill handles stuck MCP/npm descendants.
		_ = w.stdin.Close()
		w.cmd.terminate()
		timeout := piDuration("COVE_PI_SESSION_SHUTDOWN_TIMEOUT_MS", 5*time.Second)
		select {
		case <-w.exited:
			// A launcher can exit while a descendant has closed the inherited pipes.
			// Reap anything still in its process group as well.
			_ = w.cmd.kill()
		case <-time.After(timeout):
			_ = w.cmd.kill()
			select {
			case <-w.exited:
			case <-time.After(time.Second):
			}
		}
	})
}
func (w *piWorker) alive() bool {
	select {
	case <-w.done:
		return false
	default:
		return true
	}
}
func (w *piWorker) setSink(fn func(string)) { w.mu.Lock(); w.sink = fn; w.mu.Unlock() }
func piDuration(key string, def time.Duration) time.Duration {
	s := strings.TrimSpace(os.Getenv(key))
	if s == "" {
		return def
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return def
	}
	return time.Duration(n) * time.Millisecond
}
