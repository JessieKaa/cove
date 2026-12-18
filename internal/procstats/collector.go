package procstats

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

// ResidentSnapshot runs off the UI thread; implementations must honor ctx.
type ResidentSnapshot func(context.Context) (Snapshot, error)
type record struct {
	Timestamp  time.Time `json:"timestamp"`
	Tick       uint64    `json:"tick"`
	IntervalMS int64     `json:"interval_ms"`
	Group      string    `json:"group"`
	Sample     Sample    `json:"sample"`
}
type previous struct {
	at  time.Time
	cpu uint64
}
type collector struct {
	registry *Registry
	resident ResidentSnapshot
	w        io.Writer
	interval time.Duration
	tick     uint64
	prev     map[string]previous
	role     string
}

// Start starts no goroutine and emits nothing when the probe is disabled.
func Start(ctx context.Context, r *Registry, resident ResidentSnapshot, w io.Writer) {
	StartForRole(ctx, r, "desktop", resident, w)
}

// StartForRole is like Start but labels the collector's own process and direct
// children with role (for example "resident" in a standalone cove serve host).
// It still respects the COVE_PROC_STATS switch and emits nothing when disabled.
func StartForRole(ctx context.Context, r *Registry, role string, resident ResidentSnapshot, w io.Writer) {
	if !Enabled() {
		return
	}
	if role == "" {
		role = "desktop"
	}
	if r == nil {
		r = Default
	}
	if w == nil {
		w = os.Stderr
	}
	c := &collector{registry: r, resident: resident, w: w, interval: Interval(), prev: map[string]previous{}, role: role}
	go c.run(ctx)
}

func (c *collector) run(ctx context.Context) {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	if ctx.Err() == nil {
		c.emit(ctx)
	}
	for {
		select {
		case <-ticker.C:
			c.emit(ctx)
		case <-ctx.Done():
			now := time.Now()
			for _, s := range c.registry.DrainFinal() {
				c.write(now, "finished", s, false)
			}
			fmt.Fprintf(c.w, "procstats summary final ticks=%d\n", c.tick)
			return
		}
	}
}
func (c *collector) write(now time.Time, group string, s Sample, rate bool) {
	// The start time makes rates robust to PID reuse on Linux and across the
	// private resident transport. Never infer a rate without a verified identity.
	key := fmt.Sprintf("%s:%d:%d", group, s.PID, s.StartTime)
	if rate && s.StartTime != 0 && s.Status != "partial" && s.ProcCount > 0 {
		if p, ok := c.prev[key]; ok && s.CPUMS >= p.cpu && now.After(p.at) {
			v := float64(s.CPUMS-p.cpu) / now.Sub(p.at).Seconds() / 10
			s.CPUPct = &v
		}
		c.prev[key] = previous{now, s.CPUMS}
	}
	b, err := json.Marshal(record{now, c.tick, c.interval.Milliseconds(), group, s})
	if err == nil {
		fmt.Fprintf(c.w, "procstats %s\n", b)
	}
}
func (c *collector) emit(ctx context.Context) {
	c.tick++
	now := time.Now()
	role := c.role
	if role == "" {
		role = "desktop"
	}
	snap := SnapshotCurrentAs(c.registry, role)
	var rs Snapshot
	unavailable := false
	if c.resident != nil && role != "resident" {
		call, cancel := context.WithTimeout(ctx, c.interval)
		var err error
		rs, err = c.resident(call)
		cancel()
		unavailable = err != nil
	}
	seen := map[int]bool{}
	count := 0
	var totalRSS, totalCPU uint64
	write := func(group string, s Sample) {
		if s.PID <= 0 || seen[s.PID] {
			return
		}
		seen[s.PID] = true
		totalRSS += s.RSSBytes
		totalCPU += s.CPUMS
		c.write(now, group, s, true)
		count++
	}
	write(role, snap.Self)
	if c.resident != nil && !unavailable && role != "resident" {
		write("resident", rs.Self)
	}
	for _, s := range snap.Children {
		write(role+"-child", s)
	}
	if c.resident != nil && !unavailable && role != "resident" {
		for _, s := range rs.Children {
			write("resident-child", s)
		}
	}
	// Final samples are events, not live roots; never suppress them due to PID reuse.
	for _, s := range c.registry.DrainFinal() {
		c.write(now, "finished", s, false)
		count++
	}
	for _, s := range rs.Final {
		c.write(now, "finished", s, false)
		count++
	}
	fmt.Fprintf(c.w, "procstats summary tick=%d groups=%d rss_bytes=%d cpu_ms=%d resident_unavailable=%t\n", c.tick, count, totalRSS, totalCPU, unavailable)
	for key, p := range c.prev {
		if p.at != now {
			delete(c.prev, key)
		}
	}
}
