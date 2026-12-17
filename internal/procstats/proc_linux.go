//go:build linux

package procstats

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Linux exposes stat CPU times in USER_HZ, fixed at 100 on supported Linux architectures.
const clockTicks = 100

type proc struct {
	pid, ppid, pgid, threads int
	start, cpu, rss, peak    uint64
	pss                      *uint64
	io                       [6]uint64
	hasIO                    bool
}

func parseStat(s string) (proc, error) {
	var p proc
	i, j := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if i < 0 || j < i {
		return p, fmt.Errorf("invalid stat")
	}
	pid, e := strconv.Atoi(strings.TrimSpace(s[:i]))
	if e != nil {
		return p, e
	}
	f := strings.Fields(s[j+1:])
	if len(f) < 22 {
		return p, fmt.Errorf("short stat")
	}
	parse := func(i int) (uint64, error) { return strconv.ParseUint(f[i], 10, 64) }
	pp, e := strconv.Atoi(f[1])
	if e != nil {
		return p, e
	}
	pg, e := strconv.Atoi(f[2])
	if e != nil {
		return p, e
	}
	u, e := parse(11)
	if e != nil {
		return p, e
	}
	st, e := parse(12)
	if e != nil {
		return p, e
	}
	n, e := strconv.Atoi(f[17])
	if e != nil {
		return p, e
	}
	start, e := parse(19)
	if e != nil {
		return p, e
	}
	rss, e := strconv.ParseInt(f[21], 10, 64)
	if e != nil {
		return p, e
	}
	if rss < 0 {
		rss = 0
	}
	return proc{pid: pid, ppid: pp, pgid: pg, threads: n, start: start, cpu: u + st, rss: uint64(rss) * uint64(os.Getpagesize())}, nil
}
func readStat(pid int) (proc, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return proc{}, err
	}
	return parseStat(string(b))
}
func readProc(pid int) (proc, error) {
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	p, e := readStat(pid)
	if e != nil {
		return p, e
	}
	var b []byte
	if b, e = os.ReadFile(filepath.Join(dir, "status")); e == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				switch f[0] {
				case "VmRSS:":
					p.rss = n * 1024
				case "VmHWM:":
					p.peak = n * 1024
				}
			}
		}
	}
	if b, e = os.ReadFile(filepath.Join(dir, "smaps_rollup")); e == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == "Pss:" {
				n, err := strconv.ParseUint(f[1], 10, 64)
				if err == nil {
					n *= 1024
					p.pss = &n
				}
				break
			}
		}
	}
	if b, e = os.ReadFile(filepath.Join(dir, "io")); e == nil {
		keys := []string{"rchar:", "wchar:", "read_bytes:", "write_bytes:", "syscr:", "syscw:"}
		found := 0
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			for i, k := range keys {
				if f[0] == k {
					n, err := strconv.ParseUint(f[1], 10, 64)
					if err == nil {
						p.io[i] = n
						found++
					}
				}
			}
		}
		p.hasIO = found == len(keys)
	}
	// PID reuse between stat and the optional files must not combine counters
	// from two unrelated processes into one sample.
	end, err := readStat(pid)
	if err != nil || end.start != p.start {
		return proc{}, fmt.Errorf("process exited or identity changed")
	}
	return p, nil
}
func processStart(pid int) uint64 { p, _ := readStat(pid); return p.start }
func finalStatus() string         { return "io_unavailable" }
func peakRSS(s *os.ProcessState) uint64 {
	if r, ok := s.SysUsage().(*syscall.Rusage); ok && r.Maxrss > 0 {
		return uint64(r.Maxrss) * 1024
	}
	return 0
}
func snapshot(entries []entry) Snapshot {
	now := time.Now()
	out := Snapshot{GeneratedAt: now, Status: "ok", Children: []Sample{}}
	// Scanning can race exits. The root identity is checked independently below.
	dirs, _ := os.ReadDir("/proc")
	all := map[int]proc{}
	for _, d := range dirs {
		pid, e := strconv.Atoi(d.Name())
		if e != nil {
			continue
		}
		p, e := readStat(pid)
		if e == nil {
			all[pid] = p
		}
	}
	// Read more expensive counters only for processes belonging to our groups.
	wanted := map[int]bool{os.Getpid(): true}
	initial := make([]map[int]bool, len(entries))
	for i, e := range entries {
		initial[i] = selectProcesses(e, all, true)
		for pid := range initial[i] {
			wanted[pid] = true
		}
	}
	for pid := range wanted {
		old, ok := all[pid]
		if !ok {
			continue
		}
		p, err := readProc(pid)
		if err != nil || p.start != old.start {
			delete(all, pid)
			continue
		}
		all[pid] = p
	}
	self := os.Getpid()
	p, ok := all[self]
	if ok {
		out.Self = aggregate(entry{pid: self, pgid: p.pgid, start: p.start, labels: Labels{Kind: "desktop"}}, map[int]proc{self: p}, false)
	} else {
		out.Self = Sample{PID: self, RootPID: self, Status: "partial", Note: "self unavailable"}
		out.Status = "partial"
	}
	for i, e := range entries {
		s := aggregate(e, all, true)
		for pid := range initial[i] {
			if _, ok := all[pid]; !ok {
				s.Status = "partial"
				s.Note = "process exited during collection"
				break
			}
		}
		if s.Status == "partial" {
			out.Status = "partial"
		}
		out.Children = append(out.Children, s)
	}
	sort.Slice(out.Children, func(i, j int) bool { return out.Children[i].PID < out.Children[j].PID })
	return out
}
func aggregate(e entry, all map[int]proc, descendants bool) Sample {
	s := Sample{PID: e.pid, RootPID: e.pid, PGID: e.pgid, StartTime: e.start, Labels: e.labels, Status: "ok"}
	root, ok := all[e.pid]
	if !ok || e.start == 0 || root.start != e.start {
		s.Status = "partial"
		s.Note = "root missing or identity changed"
		return s
	}
	selected := selectProcesses(e, all, descendants)
	var io [6]uint64
	var pss uint64
	hasIO, hasPSS := true, true
	for pid := range selected {
		p := all[pid]
		s.ProcCount++
		s.ThreadCount += p.threads
		s.CPUMS += p.cpu * 1000 / clockTicks
		s.RSSBytes += p.rss
		s.PeakRSSBytes += p.peak
		if p.pss == nil {
			hasPSS = false
		} else {
			pss += *p.pss
		}
		if !p.hasIO {
			hasIO = false
		} else {
			for i := range io {
				io[i] += p.io[i]
			}
		}
	}
	if hasPSS {
		s.PSSBytes = &pss
	}
	if hasIO {
		s.ReadChars = &io[0]
		s.WriteChars = &io[1]
		s.ReadBytes = &io[2]
		s.WriteBytes = &io[3]
		s.ReadOps = &io[4]
		s.WriteOps = &io[5]
	} else {
		s.Status = "io_unavailable"
	}
	return s
}
func selectProcesses(e entry, all map[int]proc, descendants bool) map[int]bool {
	root, ok := all[e.pid]
	if !ok || e.start == 0 || root.start != e.start {
		return nil
	}
	selected := map[int]bool{e.pid: true}
	if descendants {
		for pid, p := range all {
			if p.pgid == e.pgid && p.start >= e.start {
				selected[pid] = true
			}
		}
		for changed := true; changed; {
			changed = false
			for pid, p := range all {
				if !selected[pid] && selected[p.ppid] && p.start >= e.start {
					selected[pid] = true
					changed = true
				}
			}
		}
	}
	return selected
}
