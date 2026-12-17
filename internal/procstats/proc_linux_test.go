//go:build linux

package procstats

import (
	"os"
	"os/exec"
	"testing"
)

func TestParseStat(t *testing.T) {
	p, err := parseStat("123 (a tricky ) name) S 1 123 0 0 0 0 0 0 0 0 42 8 0 0 0 0 3 0 99 0 2")
	if err != nil {
		t.Fatal(err)
	}
	if p.pid != 123 || p.ppid != 1 || p.pgid != 123 || p.cpu != 50 || p.threads != 3 || p.start != 99 || p.rss != 2*uint64(os.Getpagesize()) {
		t.Fatalf("unexpected: %+v", p)
	}
}
func TestAggregateIdentityAndDedup(t *testing.T) {
	all := map[int]proc{10: {pid: 10, pgid: 10, start: 100, threads: 1}, 11: {pid: 11, ppid: 10, pgid: 10, start: 101, threads: 2}, 12: {pid: 12, ppid: 11, pgid: 20, start: 102, threads: 1}}
	s := aggregate(entry{pid: 10, pgid: 10, start: 100}, all, true)
	if s.ProcCount != 3 || s.ThreadCount != 4 {
		t.Fatalf("%+v", s)
	}
	s = aggregate(entry{pid: 10, pgid: 10, start: 99}, all, true)
	if s.Status != "partial" || s.ProcCount != 0 {
		t.Fatalf("%+v", s)
	}
}
func TestFinalCPUHelper(t *testing.T) {
	if os.Getenv("PROCSTATS_CPU_HELPER") != "1" {
		return
	}
	buf := make([]byte, 2<<20)
	for i := range buf {
		buf[i] = byte(i)
	}
	for i := 0; i < 50000000; i++ {
		buf[(i*4096)&(len(buf)-1)]++
	}
	os.Exit(int(buf[0]) & 0)
}
func TestFinalCPU(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestFinalCPUHelper$")
	cmd.Env = append(os.Environ(), "PROCSTATS_CPU_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r := &Registry{}
	h := r.Register(cmd.Process.Pid, 0, Labels{Kind: "agent"})
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	h.Finish(cmd.ProcessState)
	h.Finish(cmd.ProcessState)
	final := r.DrainFinal()
	if len(final) != 1 || final[0].CPUMS == 0 || final[0].PeakRSSBytes == 0 || final[0].Status != "io_unavailable" {
		t.Fatalf("final: %+v", final)
	}
}
func TestSnapshotSelf(t *testing.T) {
	s := SnapshotCurrent(&Registry{})
	if s.Self.PID != os.Getpid() || s.Self.RSSBytes == 0 || s.Self.ProcCount != 1 {
		t.Fatalf("%+v", s.Self)
	}
}
