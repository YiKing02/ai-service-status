package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--verify-history" {
		if err := verifyHistoricalSnapshot(os.Args[2]); err != nil {
			slog.Error("historical snapshot verification failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("service status stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	config, err := loadRuntimeConfig()
	if err != nil {
		return err
	}
	if err := verifyPublicDirectory(config.PublicDir); err != nil {
		return err
	}
	store, err := NewJSONLProbeStore(config.DataDir)
	if err != nil {
		return err
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancelLifecycle := context.WithCancel(signalCtx)
	defer cancelLifecycle()
	var history HistoryReader = EmptyHistoryReader{}
	if config.DatabaseURL != "" {
		postgresHistory, err := NewPostgresHistoryReader(ctx, config.DatabaseURL)
		if err != nil {
			return err
		}
		history = postgresHistory
	}
	app := NewApp(config, store, history)
	app.lifecycle = ctx
	var schedulerDone chan struct{}
	if config.SchedulerEnabled {
		scheduler := NewScheduler(config.Pipelines, store, history)
		scheduler.handoffAt = config.ProbeHandoffAt
		schedulerDone = make(chan struct{})
		go func() {
			defer close(schedulerDone)
			scheduler.Run(ctx)
		}()
	}
	defer func() {
		cancelLifecycle()
		if schedulerDone != nil {
			<-schedulerDone
		}
		history.Close()
	}()
	server := &http.Server{
		Addr: config.ListenAddr, Handler: app.Routes(), ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
	}
	serverErrors := make(chan error, 1)
	go func() {
		slog.Info("service status listening", "address", config.ListenAddr, "scheduler_enabled", config.SchedulerEnabled)
		serverErrors <- server.ListenAndServe()
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
