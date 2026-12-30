package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

const (
	statusCacheTTL       = 2 * time.Minute
	homeMetadataCacheTTL = time.Minute
	snapshotMaxAge       = 10 * time.Minute
	snapshotRetryDelay   = 15 * time.Second
	statusRefreshTimeout = 8 * time.Second
	homeMetadataTimeout  = 10 * time.Second
)

var errSnapshotUnavailable = errors.New("monitoring snapshot unavailable")

type snapshotCache[T any] struct {
	mu         sync.Mutex
	value      T
	measuredAt time.Time
	retryAt    time.Time
	refresh    *snapshotRefresh[T]
}

type snapshotRefresh[T any] struct {
	done  chan struct{}
	value T
	err   error
}

func (cache *snapshotCache[T]) read(ctx, lifecycle context.Context, now func() time.Time,
	ttl, timeout time.Duration, name string, load func(context.Context, time.Time) (T, error),
) (T, string, error) {
	var empty T
	if err := ctx.Err(); err != nil {
		return empty, "", err
	}
	cache.mu.Lock()
	currentTime := now()
	value := cache.value
	age := currentTime.Sub(cache.measuredAt)
	usable := !cache.measuredAt.IsZero() && age < snapshotMaxAge
	if usable && age < ttl {
		cache.mu.Unlock()
		return value, "hit", nil
	}

	refresh := cache.refresh
	cacheStatus := "wait"
	if refresh == nil && !currentTime.Before(cache.retryAt) && lifecycle.Err() == nil {
		refresh = &snapshotRefresh[T]{done: make(chan struct{})}
		cache.refresh = refresh
		cacheStatus = "miss"
		go cache.load(lifecycle, now, currentTime, timeout, name, refresh, load)
	}
	cache.mu.Unlock()

	if usable {
		return value, "stale", nil
	}
	if refresh == nil {
		return empty, "", errSnapshotUnavailable
	}
	select {
	case <-ctx.Done():
		return empty, "", ctx.Err()
	case <-refresh.done:
		return refresh.value, cacheStatus, refresh.err
	}
}

func (cache *snapshotCache[T]) load(lifecycle context.Context, now func() time.Time, measuredAt time.Time,
	timeout time.Duration, name string, refresh *snapshotRefresh[T], load func(context.Context, time.Time) (T, error),
) {
	ctx, cancel := context.WithTimeout(lifecycle, timeout)
	defer cancel()
	refresh.value, refresh.err = load(ctx, measuredAt)
	if refresh.err != nil && lifecycle.Err() == nil {
		slog.Warn("monitoring snapshot refresh failed", "snapshot", name, "error", refresh.err)
	}

	cache.mu.Lock()
	if refresh.err == nil {
		cache.value = refresh.value
		cache.measuredAt = measuredAt
		cache.retryAt = time.Time{}
	} else {
		cache.retryAt = now().Add(snapshotRetryDelay)
	}
	cache.refresh = nil
	close(refresh.done)
	cache.mu.Unlock()
}
