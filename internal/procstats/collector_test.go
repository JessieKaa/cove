package procstats

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSnapshotRoles(t *testing.T) {
	r := &Registry{}
	if got := SnapshotCurrentAs(r, "resident").Self.Kind; got != "resident" {
		t.Fatal(got)
	}
	if got := SnapshotCurrent(r).Self.Kind; got != "desktop" {
		t.Fatal(got)
	}
}
func TestCollectorMergeAndSmoke(t *testing.T) {
	var b bytes.Buffer
	r := &Registry{}
	r.Register(987654, 0, Labels{Kind: "agent"})
	c := collector{registry: r, w: &b, interval: time.Second, prev: map[string]previous{}, resident: func(context.Context) (Snapshot, error) {
		return Snapshot{Self: Sample{PID: 987654, Labels: Labels{Kind: "resident"}}, Children: []Sample{{PID: 987655, Labels: Labels{Kind: "worker"}}}}, nil
	}}
	c.emit(context.Background())
	groups := map[string]int{}
	scanner := bufio.NewScanner(&b)
	var line string
	for scanner.Scan() {
		s := scanner.Text()
		if strings.HasPrefix(s, "procstats {") {
			var rec record
			if err := json.Unmarshal([]byte(strings.TrimPrefix(s, "procstats ")), &rec); err != nil {
				t.Fatal(err)
			}
			groups[rec.Group]++
			if rec.Group == "desktop" {
				line = s
			}
		}
	}
	if groups["desktop"] != 1 || groups["resident"] != 1 || groups["resident-child"] != 1 || groups["desktop-child"] != 0 {
		t.Fatalf("groups: %v", groups)
	}
	if line == "" {
		t.Fatal("missing desktop record")
	}
	t.Log(line)
}

type lineWriter struct{ ch chan string }

func (w lineWriter) Write(p []byte) (int, error) { w.ch <- string(p); return len(p), nil }
func TestCollectorStartAndStop(t *testing.T) {
	t.Setenv("COVE_PROC_STATS", "1")
	ctx, cancel := context.WithCancel(context.Background())
	w := lineWriter{ch: make(chan string, 32)}
	Start(ctx, &Registry{}, nil, w)
	defer cancel()
	initial := false
	for !initial {
		select {
		case s := <-w.ch:
			if strings.Contains(s, "summary tick=") {
				initial = true
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no initial tick")
		}
	}
	cancel()
	for {
		select {
		case s := <-w.ch:
			if strings.Contains(s, "summary final") {
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("collector did not stop")
		}
	}
}
func TestCPUPercentUsesTimeAndIdentity(t *testing.T) {
	var b bytes.Buffer
	c := collector{w: &b, interval: time.Second, prev: map[string]previous{}}
	now := time.Unix(10, 0)
	s := Sample{PID: 42, StartTime: 100, ProcCount: 1, Status: "ok", CPUMS: 100}
	c.write(now, "desktop-child", s, true)
	s.CPUMS = 600
	c.write(now.Add(time.Second), "desktop-child", s, true)
	s.StartTime = 101
	s.CPUMS = 900
	c.write(now.Add(2*time.Second), "desktop-child", s, true)
	scanner := bufio.NewScanner(&b)
	var records []record
	for scanner.Scan() {
		var r record
		if err := json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "procstats ")), &r); err != nil {
			t.Fatal(err)
		}
		records = append(records, r)
	}
	if len(records) != 3 || records[0].Sample.CPUPct != nil || records[1].Sample.CPUPct == nil || *records[1].Sample.CPUPct != 50 || records[2].Sample.CPUPct != nil {
		t.Fatalf("rates: %+v", records)
	}
}
func TestCollectorUnavailableAndFinal(t *testing.T) {
	var b bytes.Buffer
	r := &Registry{}
	h := r.Register(os.Getpid(), 0, Labels{Kind: "agent"})
	h.Finish(nil)
	c := collector{registry: r, w: &b, interval: time.Second, prev: map[string]previous{}, resident: func(context.Context) (Snapshot, error) { return Snapshot{}, errors.New("unavailable") }}
	c.emit(context.Background())
	s := b.String()
	if !strings.Contains(s, `"group":"finished"`) || !strings.Contains(s, "resident_unavailable=true") {
		t.Fatal(s)
	}
}

func TestCollectorResidentRoleGroups(t *testing.T) {
	var b bytes.Buffer
	r := &Registry{}
	// Use a synthetic child root so the collector emits both resident and
	// resident-child groups without relying on the test process tree.
	r.Register(987654, 0, Labels{Kind: "agent", Provider: "synthetic"})
	c := collector{registry: r, w: &b, interval: time.Second, prev: map[string]previous{}, role: "resident"}
	c.emit(context.Background())
	var groups []string
	scanner := bufio.NewScanner(&b)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "procstats {") {
			continue
		}
		var rec record
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "procstats ")), &rec); err != nil {
			t.Fatal(err)
		}
		groups = append(groups, rec.Group)
	}
	hasResident, hasChild := false, false
	for _, g := range groups {
		if g == "resident" {
			hasResident = true
		}
		if g == "resident-child" {
			hasChild = true
		}
		if g == "desktop" || g == "desktop-child" {
			t.Fatalf("server collector emitted desktop group %q: %v", g, groups)
		}
	}
	if !hasResident || !hasChild {
		t.Fatalf("missing resident groups: %v", groups)
	}
}
