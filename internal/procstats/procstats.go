// Package procstats provides opt-in process resource snapshots.
package procstats

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Labels struct {
	Kind     string `json:"kind"`
	Provider string `json:"provider,omitempty"`
	ThreadID string `json:"thread_id,omitempty"`
	Label    string `json:"label,omitempty"`
}
type Sample struct {
	PID       int    `json:"pid"`
	RootPID   int    `json:"root_pid"`
	PGID      int    `json:"pgid"`
	StartTime uint64 `json:"start_time_ticks,omitempty"`
	Labels
	ProcCount    int      `json:"proc_count"`
	ThreadCount  int      `json:"thread_count"`
	CPUMS        uint64   `json:"cpu_ms"`
	CPUPct       *float64 `json:"cpu_pct,omitempty"`
	RSSBytes     uint64   `json:"rss_bytes"`
	PSSBytes     *uint64  `json:"pss_bytes,omitempty"`
	PeakRSSBytes uint64   `json:"peak_rss_bytes"`
	ReadChars    *uint64  `json:"read_chars,omitempty"`
	WriteChars   *uint64  `json:"write_chars,omitempty"`
	ReadBytes    *uint64  `json:"read_bytes,omitempty"`
	WriteBytes   *uint64  `json:"write_bytes,omitempty"`
	ReadOps      *uint64  `json:"read_ops,omitempty"`
	WriteOps     *uint64  `json:"write_ops,omitempty"`
	Status       string   `json:"status"`
	Note         string   `json:"note,omitempty"`
}

// ProcessSample is the resource record for a process group.
type ProcessSample = Sample

type Snapshot struct {
	GeneratedAt time.Time `json:"generated_at"`
	Status      string    `json:"status"`
	Self        Sample    `json:"self"`
	Children    []Sample  `json:"children"`
	Final       []Sample  `json:"final,omitempty"`
}

type entry struct {
	pid, pgid int
	start     uint64
	labels    Labels
}
type Registry struct {
	mu      sync.Mutex
	entries map[*Handle]entry
	final   []Sample
}
type Handle struct{ registry *Registry }

var Default = &Registry{}
var remoteUsers atomic.Int64

// AcquireRemote enables registration for an attached, opted-in desktop even
// when the resident predates its environment. Release when the lease closes.
func AcquireRemote() func() {
	remoteUsers.Add(1)
	var once sync.Once
	return func() { once.Do(func() { remoteUsers.Add(-1) }) }
}

// Enabled treats common false values as disabled.
func Enabled() bool {
	s := strings.ToLower(strings.TrimSpace(os.Getenv("COVE_PROC_STATS")))
	return remoteUsers.Load() > 0 || (s != "" && s != "0" && s != "false" && s != "no" && s != "off")
}
func Interval() time.Duration {
	n, err := strconv.Atoi(os.Getenv("COVE_PROC_STATS_INTERVAL_MS"))
	if err != nil || int64(n) > int64((1<<63-1)/time.Millisecond) {
		return 5 * time.Second
	}
	if n < 1000 {
		n = 1000
	}
	return time.Duration(n) * time.Millisecond
}

// Register records the identity of a running root. A missing start time is never
// matched against a later process with the same PID.
func (r *Registry) Register(pid, pgid int, labels Labels) *Handle {
	if pid <= 0 {
		return nil
	}
	if pgid == 0 {
		pgid = pid
	}
	start := processStart(pid)
	h := &Handle{registry: r}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries == nil {
		r.entries = make(map[*Handle]entry)
	}
	r.entries[h] = entry{pid, pgid, start, labels}
	return h
}
func (h *Handle) Update(labels Labels) {
	if h == nil {
		return
	}
	r := h.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.entries[h]; ok {
		e.labels = labels
		r.entries[h] = e
	}
}

// Finish removes the registration exactly once and retains a final rusage sample.
func (h *Handle) Finish(state *os.ProcessState) {
	if h == nil {
		return
	}
	r := h.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[h]
	if !ok {
		return
	}
	delete(r.entries, h)
	s := Sample{PID: e.pid, RootPID: e.pid, PGID: e.pgid, StartTime: e.start, Labels: e.labels, Status: finalStatus(), Note: "final process state; descendant and I/O counters unavailable"}
	if state != nil {
		s.CPUMS = uint64((state.UserTime() + state.SystemTime()) / time.Millisecond)
		s.PeakRSSBytes = peakRSS(state)
	}
	if len(r.final) >= 1024 {
		copy(r.final, r.final[1:])
		r.final = r.final[:1023]
	}
	r.final = append(r.final, s)
}
func (r *Registry) entriesCopy() []entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]entry, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e)
	}
	return out
}

// DrainFinal consumes finished roots; callers should drain periodically.
func (r *Registry) DrainFinal() []Sample {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.final
	r.final = nil
	return out
}
func SnapshotCurrent(r *Registry) Snapshot { return SnapshotCurrentAs(r, "desktop") }

// SnapshotCurrentAs labels self for the process hosting the registry.
func SnapshotCurrentAs(r *Registry, kind string) Snapshot {
	if r == nil {
		r = Default
	}
	s := snapshot(r.entriesCopy())
	s.Self.Kind = kind
	return s
}
