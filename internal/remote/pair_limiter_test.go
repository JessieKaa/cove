package remote

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func pairRequest(h http.Handler, addr, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/v1/pair", strings.NewReader(body))
	r.RemoteAddr = addr
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestPairLimiterHTTP(t *testing.T) {
	a, _ := NewAuthStore("")
	now := time.Unix(1000, 0)
	a.pairLimiter.now = func() time.Time { return now }
	s := NewServer(nil, a)
	for i := 0; i < 5; i++ {
		w := pairRequest(s, "192.0.2.1:99", `{"code":"wrong"}`)
		if w.Code != 401 || !strings.Contains(w.Body.String(), "invalid or expired pairing code") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	code := a.CreatePairingCode(time.Minute)
	w := pairRequest(NewServer(nil, a), "192.0.2.1:99", fmt.Sprintf(`{"code":%q}`, code))
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
	var b map[string]any
	if json.Unmarshal(w.Body.Bytes(), &b) != nil || b["error"] == nil || b["retry_after_seconds"] != float64(60) {
		t.Fatal(b)
	}
	now = now.Add(30 * time.Second)
	w = pairRequest(s, "192.0.2.1:99", `{`)
	if w.Header().Get("Retry-After") != "30" {
		t.Fatal(w.Header())
	}
	now = now.Add(30 * time.Second)
	w = pairRequest(s, "192.0.2.1:99", fmt.Sprintf(`{"code":%q}`, code))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for i := 0; i < 5; i++ {
		if w = pairRequest(s, "192.0.2.1:99", `{`); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	w = pairRequest(s, "192.0.2.1:99", `{`)
	if w.Code != 429 || w.Header().Get("Retry-After") != "12" {
		t.Fatal(w.Code, w.Header())
	}
	now = now.Add(12 * time.Second)
	if w = pairRequest(s, "192.0.2.1:99", `{`); w.Code != 400 {
		t.Fatal(w.Code)
	}
}
func TestPairLockEscalation(t *testing.T) {
	a, _ := NewAuthStore("")
	now := time.Unix(1000, 0)
	a.pairLimiter.now = func() time.Time { return now }
	s := NewServer(nil, a)
	for _, d := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 15 * time.Minute} {
		for i := 0; i < 5; i++ {
			w := pairRequest(s, "192.0.2.2:1", `{"code":"bad"}`)
			if w.Code != 401 {
				t.Fatal(w.Code, w.Body.String())
			}
		}
		w := pairRequest(s, "192.0.2.2:1", `{}`)
		if w.Code != 429 || w.Header().Get("Retry-After") != fmt.Sprint(int(d.Seconds())) {
			t.Fatal(w.Code, w.Header())
		}
		now = now.Add(d)
	}
}
func TestPairGlobalAndBound(t *testing.T) {
	l := newPairLimiter()
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	for i := 0; i < 30; i++ {
		if err := l.allow(fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.allow("new"); err == nil {
		t.Fatal("global limit missing")
	}
	now = now.Add(2 * time.Second)
	if err := l.allow("new"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4200; i++ {
		_ = l.allow(fmt.Sprintf("source-%d", i))
	}
	if len(l.sources) > 4096 {
		t.Fatal(len(l.sources))
	}
	now = now.Add(31 * time.Minute)
	_ = l.allow("fresh")
	if len(l.sources) != 1 {
		t.Fatal(len(l.sources))
	}
}
func TestPairSourceIP(t *testing.T) {
	r := httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "[::ffff:192.0.2.1]:42"
	r.Header.Set("X-Forwarded-For", "203.0.113.1, 2001:db8:1:2::1234")
	if got := pairSourceIP(r); got != "192.0.2.1" {
		t.Fatal(got)
	}
	relayHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if got := pairSourceIP(r); got != "2001:db8:1:2::/64" {
			t.Fatal(got)
		}
		r.RemoteAddr = "[2001:db8:1:2::abcd]:1"
		r.Header.Del("X-Forwarded-For")
		if got := pairSourceIP(r); got != "2001:db8:1:2::/64" {
			t.Fatal(got)
		}
	})).ServeHTTP(httptest.NewRecorder(), r)
}
func TestPairConcurrent(t *testing.T) {
	a, _ := NewAuthStore("")
	s := NewServer(nil, a)
	var wg sync.WaitGroup
	results := make(chan int, 40)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- pairRequest(s, "192.0.2.3:7", `{"code":"bad"}`).Code }()
	}
	wg.Wait()
	close(results)
	counts := map[int]int{}
	for c := range results {
		counts[c]++
	}
	if counts[401] != 5 || counts[429] != 35 {
		t.Fatal(counts)
	}
	code := a.CreatePairingCode(time.Minute)
	if w := pairRequest(s, "192.0.2.3:7", fmt.Sprintf(`{"code":%q}`, code)); w.Code != 429 {
		t.Fatal(w.Code)
	}
	if _, _, err := a.ExchangePairingCode(code, ""); err != nil {
		t.Fatal(err)
	}
}
