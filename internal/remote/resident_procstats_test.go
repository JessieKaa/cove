package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"cove/internal/core"
)

func TestResidentPrivateProcStats(t *testing.T) {
	auth, _ := NewAuthStore("")
	h, err := newResident(core.Options{PrefsPath: shortPreferences(t)}, auth, &approvalRunner{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	lease, err := h.client.Attach(t.Context(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	snap, err := lease.ProcStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Self.Kind != "resident" || snap.Self.PID != os.Getpid() {
		t.Fatalf("snapshot: %+v", snap)
	}
	req := httptest.NewRequest(http.MethodGet, "/procstats", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("public endpoint: %d", w.Code)
	}
	h.transition.Lock()
	saved := h.session
	h.session = nil
	h.transition.Unlock()
	_, err = lease.ProcStats(t.Context())
	h.transition.Lock()
	h.session = saved
	h.transition.Unlock()
	if err == nil {
		t.Fatal("stale session accepted")
	}
	lease.Close()
	if _, err := lease.ProcStats(t.Context()); err == nil {
		t.Fatal("closed session accepted")
	}
}
func TestDesktopLeaseProcStatsOldResident(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer s.Close()
	client := s.Client()
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme = "http"
		r.URL.Host = strings.TrimPrefix(s.URL, "http://")
		return http.DefaultTransport.RoundTrip(r)
	})
	lease := &DesktopLease{storage: client}
	if _, err := lease.ProcStats(context.Background()); err == nil {
		t.Fatal("404 accepted")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
