package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type unavailableHistory struct{ EmptyHistoryReader }

func (unavailableHistory) Probes(context.Context, []PipelineConfig, int64, int64) ([]ProbeRecord, error) {
	return nil, errors.New("history unavailable")
}

func TestHistoryOutageKeepsSnapshotTimestampWithBoundedStaleness(t *testing.T) {
	var now atomic.Int64
	now.Store(2_000_000)
	history := &controlledStatusHistory{entered: make(chan struct{}), resume: make(chan struct{})}
	pipeline := PipelineConfig{DisplayName: "gpt-plus", GroupName: "gpt-plus", Kind: "service-line", ProbeModel: "local-model", BaseURLEnv: "TEST_UNUSED", ProbeIntervalSeconds: 120}
	store, err := NewJSONLProbeStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(RuntimeConfig{Pipelines: []PipelineConfig{pipeline}}, store, history)
	app.now = func() time.Time { return time.Unix(now.Load(), 0) }
	server := httptest.NewServer(app.Routes())
	defer server.Close()
	var unblock sync.Once
	defer unblock.Do(func() { close(history.resume) })
	client := &http.Client{Timeout: time.Second}
	read := func() (ServiceStatusResponse, string, int, error) {
		resp, err := client.Get(server.URL + "/api/service_status")
		if err != nil {
			return ServiceStatusResponse{}, "", 0, err
		}
		defer resp.Body.Close()
		var status ServiceStatusResponse
		err = json.NewDecoder(resp.Body).Decode(&status)
		return status, resp.Header.Get("X-Service-Status-Cache"), resp.StatusCode, err
	}
	first, header, code, err := read()
	if err != nil || code != 200 || header != "miss" || !first.Success || first.Data.RefreshedAt != now.Load() {
		t.Fatalf("initial response: %+v %q %d %v", first, header, code, err)
	}
	for index := range 5 {
		err := store.Append(ProbeRecord{GroupName: pipeline.GroupName, ModelName: pipeline.ProbeModel, Period: "1h", TestTime: now.Load() + int64(index), Success: true})
		if err != nil {
			t.Fatal(err)
		}
		_, header, _, err := read()
		if err != nil || header != "hit" || history.calls.Load() != 1 {
			t.Fatalf("probe write forced a rebuild: %q calls=%d %v", header, history.calls.Load(), err)
		}
	}
	now.Add(int64(statusCacheTTL / time.Second))
	history.offline.Store(true)
	var visitors sync.WaitGroup
	for range 24 {
		visitors.Go(func() {
			stale, header, code, err := read()
			if err != nil || code != 200 || header != "stale" || stale.Data.RefreshedAt != first.Data.RefreshedAt {
				t.Errorf("blocked refresh changed or withheld the snapshot: %q %d %v", header, code, err)
			}
		})
	}
	visitors.Wait()
	select {
	case <-history.entered:
	case <-time.After(time.Second):
		t.Fatal("history refresh never started")
	}
	if history.calls.Load() != 2 {
		t.Fatalf("expected one in-flight revalidation, history calls=%d", history.calls.Load())
	}
	unblock.Do(func() { close(history.resume) })
	waitForSnapshotRefresh(t, &app.statusSnapshot)
	if stale, header, _, err := read(); err != nil || header != "stale" || history.calls.Load() != 2 || stale.Data.RefreshedAt != first.Data.RefreshedAt {
		t.Fatalf("outage retried immediately or extended freshness: cache=%q calls=%d err=%v", header, history.calls.Load(), err)
	}

	now.Store(first.Data.RefreshedAt + int64(snapshotMaxAge/time.Second))
	if reply, _, code, err := read(); err != nil || code != 500 || reply.Success {
		t.Fatalf("expired snapshot survived the hard age limit: code=%d err=%v", code, err)
	}

	history.offline.Store(false)
	now.Add(int64(snapshotRetryDelay / time.Second))
	fresh, header, code, err := read()
	if err != nil || code != 200 || header != "miss" || fresh.Data.RefreshedAt != now.Load() || fresh.Data.Pipelines[0].RequestCount != 5 {
		t.Fatalf("fresh probe records did not recover: %q %d %+v %v", header, code, fresh.Data.Pipelines, err)
	}
}

type controlledStatusHistory struct {
	EmptyHistoryReader
	calls   atomic.Int64
	offline atomic.Bool
	entered chan struct{}
	resume  chan struct{}
}

func (history *controlledStatusHistory) Probes(ctx context.Context, _ []PipelineConfig, _, _ int64) ([]ProbeRecord, error) {
	if history.calls.Add(1) == 2 {
		close(history.entered)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-history.resume:
		}
	}
	if history.offline.Load() {
		return nil, errors.New("history unavailable")
	}
	return nil, nil
}

func waitForSnapshotRefresh[T any](t *testing.T, cache *snapshotCache[T]) {
	t.Helper()
	cache.mu.Lock()
	refresh := cache.refresh
	cache.mu.Unlock()
	if refresh != nil {
		select {
		case <-refresh.done:
		case <-time.After(2 * time.Second):
			t.Fatal("snapshot refresh did not finish")
		}
	}
}
