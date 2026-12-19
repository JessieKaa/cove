package remote

import (
	"context"
	"hash/fnv"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// PairRateLimitError reports how long a pairing client should wait.
type PairRateLimitError struct{ RetryAfter time.Duration }

func (e *PairRateLimitError) Error() string { return "too many pairing attempts" }

type pairBucket struct {
	tokens  float64
	updated time.Time
}

func (b *pairBucket) refill(now time.Time, capacity float64, interval time.Duration) {
	if b.updated.IsZero() {
		b.tokens = capacity
		b.updated = now
		return
	}
	if now.After(b.updated) {
		b.tokens += float64(now.Sub(b.updated)) / float64(interval)
		if b.tokens > capacity {
			b.tokens = capacity
		}
		b.updated = now
	}
}
func (b *pairBucket) wait(interval time.Duration) time.Duration {
	if b.tokens >= 1 {
		return 0
	}
	return time.Duration(math.Ceil((1 - b.tokens) * float64(interval)))
}

type pairSource struct {
	bucket                pairBucket
	failures              int
	lockedUntil, lastSeen time.Time
}
type pairLimiter struct {
	mu      sync.Mutex
	stripes [256]sync.Mutex // serialize same-source attempts without holding the limiter lock during I/O
	now     func() time.Time
	global  pairBucket
	sources map[string]*pairSource
}

func newPairLimiter() *pairLimiter {
	return &pairLimiter{now: time.Now, sources: make(map[string]*pairSource)}
}
func (l *pairLimiter) sourceLock(source string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(source))
	return &l.stripes[h.Sum32()%uint32(len(l.stripes))]
}
func (l *pairLimiter) allow(source string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// Idle state expires only after all possible lockouts have ended.
	for key, s := range l.sources {
		if now.Sub(s.lastSeen) >= 30*time.Minute && !now.Before(s.lockedUntil) {
			delete(l.sources, key)
		}
	}
	s := l.sources[source]
	if s == nil {
		if len(l.sources) >= 4096 {
			var oldest string
			var at time.Time
			for k, v := range l.sources {
				if at.IsZero() || v.lastSeen.Before(at) {
					oldest = k
					at = v.lastSeen
				}
			}
			delete(l.sources, oldest)
		}
		s = &pairSource{}
		l.sources[source] = s
	}
	s.lastSeen = now
	if now.Before(s.lockedUntil) {
		return &PairRateLimitError{RetryAfter: s.lockedUntil.Sub(now)}
	}
	s.bucket.refill(now, 5, 12*time.Second)
	l.global.refill(now, 30, 2*time.Second)
	wait := s.bucket.wait(12 * time.Second)
	if w := l.global.wait(2 * time.Second); w > wait {
		wait = w
	}
	if wait > 0 {
		return &PairRateLimitError{RetryAfter: wait}
	}
	s.bucket.tokens--
	l.global.tokens--
	return nil
}
func (l *pairLimiter) result(source string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.sources[source]
	if s == nil {
		return
	}
	if err == nil {
		delete(l.sources, source)
		return
	}
	if err != ErrInvalidPairCode {
		return
	}
	s.failures++
	if s.failures%5 == 0 {
		d := time.Minute
		if s.failures >= 15 {
			d = 15 * time.Minute
		} else if s.failures >= 10 {
			d = 5 * time.Minute
		}
		s.lockedUntil = l.now().Add(d)
	}
}

type relayContextKey struct{}

func relayHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), relayContextKey{}, true)))
	})
}
func pairSourceIP(r *http.Request) string {
	addr := r.RemoteAddr
	// Only the tunnel handler sets this marker. The relay reverse proxy appends
	// its observed peer to XFF, so untrusted earlier entries must be ignored.
	if r.Context().Value(relayContextKey{}) == true {
		values := r.Header.Values("X-Forwarded-For")
		for i := len(values) - 1; i >= 0; i-- {
			parts := strings.Split(values[i], ",")
			for j := len(parts) - 1; j >= 0; j-- {
				if v := strings.TrimSpace(parts[j]); v != "" {
					addr = v
					goto found
				}
			}
		}
	}
found:
	if host, _, err := net.SplitHostPort(addr); err == nil {
		addr = host
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

// checkPairAttempt reserves both rate tokens before the request body is read.
func (s *AuthStore) checkPairAttempt(source string) error { return s.pairLimiter.allow(source) }

// exchangePairingCodeFromSource records the result of an already admitted attempt.
func (s *AuthStore) exchangePairingCodeFromSource(source, code, name, clientID, kind string) (PairedDevice, string, error) {
	dev, token, err := s.ExchangePairingCodeWithKind(code, name, clientID, kind)
	s.pairLimiter.result(source, err)
	return dev, token, err
}
