package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestPiWorkerOutOfOrderResponsesAndEvent(t *testing.T) {
	_, dir := piTestFixture(t)
	t.Setenv("COVE_TEST_PI_REORDER", "1")
	r := NewExecRunner()
	defer r.Close()
	w, err := r.piAcquire(t.Context(), PiSessionRef{ThreadID: "order", Workdir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer r.piPool.release(w)
	events := make(chan string, 1)
	w.setSink(func(line string) { events <- line })
	defer w.setSink(nil)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second*3)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 1; i <= 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			raw, err := w.call(ctx, "get_session_stats", map[string]any{"value": i})
			if err == nil {
				var result struct {
					Echo int `json:"echo"`
				}
				if e := json.Unmarshal(raw, &result); e != nil || result.Echo != i {
					err = fmt.Errorf("%d got %s: %v", i, raw, e)
				}
			}
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-events:
	case <-ctx.Done():
		t.Fatal("event missing")
	}
}
