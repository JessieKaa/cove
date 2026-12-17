//go:build !linux

package procstats

import (
	"os"
	"time"
)

func processStart(int) uint64         { return 0 }
func finalStatus() string             { return "platform_unsupported" }
func peakRSS(*os.ProcessState) uint64 { return 0 }
func snapshot(entries []entry) Snapshot {
	s := Snapshot{GeneratedAt: time.Now(), Status: "platform_unsupported", Self: Sample{PID: os.Getpid(), RootPID: os.Getpid(), Labels: Labels{Kind: "desktop"}, Status: "platform_unsupported"}, Children: []Sample{}}
	for _, e := range entries {
		s.Children = append(s.Children, Sample{PID: e.pid, RootPID: e.pid, PGID: e.pgid, Labels: e.labels, Status: "platform_unsupported"})
	}
	return s
}
