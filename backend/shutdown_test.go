package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestIntentionalShutdownDoesNotRecordProbeFailure(t *testing.T) {
	store := &MemoryProbeStore{}
	scheduler := NewScheduler(nil, store, EmptyHistoryReader{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	scheduler.runProbe(ctx, PipelineConfig{GroupName: "gpt-plus", Kind: "service-line", KeyEnv: "MISSING_TEST_KEY"}, "1h")
	records, err := store.ReadSince(0)
	if err != nil || len(records) != 0 {
		t.Fatalf("shutdown recorded a false probe failure: %+v error=%v", records, err)
	}
}

func TestSchedulerHandoffDrainsBeforeReplacementAndKeepsCadence(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	entered, release, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	var unblock sync.Once
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-req.Context().Done():
				t.Error("running probe canceled during graceful handoff")
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer probe.Close()
	defer unblock.Do(func() { close(release) })
	t.Setenv("TEST_HANDOFF_BASE", probe.URL)
	pipeline := PipelineConfig{DisplayName: "front", GroupName: "front", Kind: "entry",
		BaseURLEnv: "TEST_HANDOFF_BASE", ProbePath: "/ping", ProbeIntervalSeconds: 120}
	pipelines := []PipelineConfig{pipeline}
	data := t.TempDir()
	activeStore, err := NewJSONLProbeStore(data)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(2_000_000, 0)
	active := NewScheduler(pipelines, activeStore, EmptyHistoryReader{})
	active.now = func() time.Time { return clock }
	go func() {
		defer close(exited)
		active.Run(ctx)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("scheduler did not reach local upstream")
	}
	passiveStore, err := NewJSONLProbeStore(data)
	if err != nil {
		t.Fatal(err)
	}
	passive := NewApp(RuntimeConfig{Pipelines: pipelines}, passiveStore, EmptyHistoryReader{})
	passive.now = active.now
	for _, path := range []string{"/healthz", "/api/service_status"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		passive.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || calls.Load() != 1 {
			t.Fatalf("passive candidate triggered a probe: %s %d calls=%d", path, rec.Code, calls.Load())
		}
	}
	stop()
	select {
	case <-exited:
		t.Fatal("active scheduler exited before its in-flight probe was persisted")
	case <-time.After(25 * time.Millisecond):
	}
	unblock.Do(func() { close(release) })
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("active scheduler did not drain")
	}
	replacement := NewScheduler(pipelines, passiveStore, EmptyHistoryReader{})
	replacement.now = func() time.Time { return clock.Add(time.Second) }
	replacement.schedule(context.Background())
	replacement.probes.Wait()
	if calls.Load() != 1 {
		t.Fatalf("replacement duplicated the completed interval: %d probes", calls.Load())
	}
	replacement.now = func() time.Time { return clock.Add(120 * time.Second) }
	replacement.schedule(context.Background())
	replacement.probes.Wait()
	records, err := passiveStore.ReadSince(0)
	if err != nil || len(records) != 2 || calls.Load() != 2 || !records[0].Success || !records[1].Success {
		t.Fatalf("replacement did not resume normal cadence: calls=%d records=%+v err=%v", calls.Load(), records, err)
	}
}

func TestLegacyHandoffProtectsUnrecordedProbeIntervals(t *testing.T) {
	scheduler := NewScheduler(nil, &MemoryProbeStore{}, EmptyHistoryReader{})
	scheduler.handoffAt = 2_000_000
	pipeline := PipelineConfig{GroupName: "local"}
	for _, schedule := range []struct {
		period   string
		interval int64
	}{{"1h", 120}, {sharedProbePeriod, 600}, {"24h", 7200}} {
		at := scheduler.handoffAt + schedule.interval
		if scheduler.claim(pipeline, schedule.period, schedule.interval, nil, at-1) {
			t.Fatalf("%s could repeat an old in-flight attempt", schedule.period)
		}
		if !scheduler.claim(pipeline, schedule.period, schedule.interval, nil, at) {
			t.Fatalf("%s did not resume at its next interval", schedule.period)
		}
	}
}
