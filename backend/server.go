package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type App struct {
	pipelines        []PipelineConfig
	store            ProbeStore
	history          HistoryReader
	publicDir        string
	newAPIBaseURL    string
	schedulerEnabled bool
	now              func() time.Time
	lifecycle        context.Context
	statusSnapshot     snapshotCache[ServiceStatusPayload]
	cacheRatesSnapshot snapshotCache[CacheRatesPayload]
	homeMetadata       snapshotCache[map[string]json.RawMessage]
}

func NewApp(config RuntimeConfig, store ProbeStore, history HistoryReader) *App {
	return &App{
		pipelines: config.Pipelines, store: store, history: history,
		publicDir: config.PublicDir, newAPIBaseURL: config.NewAPIBaseURL,
		schedulerEnabled: config.SchedulerEnabled, now: time.Now, lifecycle: context.Background(),
	}
}

func (app *App) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/service_status", requireInternalDirect(app.handleServiceStatus))
	mux.HandleFunc("GET /api/public_status", app.handlePublicStatus)
	mux.HandleFunc("GET /api/cache_rates", app.handleCacheRates)
	mux.HandleFunc("GET /api/home_overview", requireInternalDirect(app.handleHomeOverview))
	mux.HandleFunc("GET /healthz", app.handleHealth)
	mux.HandleFunc("GET /health", app.handleHealth)
	mux.HandleFunc("GET /", app.handleIndex)
	mux.HandleFunc("GET /service-status", app.handleIndex)
	mux.HandleFunc("GET /service-status/", app.handleIndex)
	mux.HandleFunc("GET /source.tar.gz", app.handleSourceArchive)
	mux.Handle("GET /assets/", app.assetsHandler())
	return securityHeaders(mux)
}

func (app *App) statusPayload(ctx context.Context) (ServiceStatusPayload, string, error) {
	return app.statusSnapshot.read(ctx, app.lifecycle, app.now, statusCacheTTL,
		statusRefreshTimeout, "service status", func(ctx context.Context, measuredAt time.Time) (ServiceStatusPayload, error) {
			return app.buildStatusPayload(ctx, measuredAt.Unix())
		})
}

func (app *App) buildStatusPayload(ctx context.Context, nowTs int64) (ServiceStatusPayload, error) {
	storeRecords, err := app.store.ReadSince(nowTs - windowSeconds)
	if err != nil {
		return ServiceStatusPayload{}, err
	}
	historyRecords, err := app.history.Probes(ctx, app.pipelines, nowTs-windowSeconds, nowTs)
	if err != nil {
		return ServiceStatusPayload{}, err
	}
	trafficRecords, err := app.history.Traffic(ctx, app.pipelines, nowTs-windowSeconds, nowTs)
	if err != nil {
		return ServiceStatusPayload{}, err
	}
	abilities, err := app.history.Abilities(ctx, app.pipelines)
	if err != nil {
		return ServiceStatusPayload{}, err
	}
	return buildPayload(app.pipelines, append(historyRecords, storeRecords...), trafficRecords, abilities, nowTs), nil
}

func (app *App) handleServiceStatus(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	payload, cacheStatus, err := app.statusPayload(request.Context())
	if request.Context().Err() != nil {
		return
	}
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, ServiceStatusResponse{Success: false, Message: "服务状态暂时不可用，请稍后重试"})
		return
	}
	writer.Header().Set("X-Service-Status-Cache", cacheStatus)
	writeJSON(writer, http.StatusOK, ServiceStatusResponse{Success: true, Data: payload})
}

func (app *App) handlePublicStatus(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	payload, cacheStatus, err := app.statusPayload(request.Context())
	if request.Context().Err() != nil {
		return
	}
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, PublicStatusResponse{Success: false, Message: "服务状态暂时不可用，请稍后重试"})
		return
	}
	writer.Header().Set("X-Service-Status-Cache", cacheStatus)
	writeJSON(writer, http.StatusOK, PublicStatusResponse{Success: true, Data: buildPublicStatusPayload(payload)})
}

func (app *App) handleCacheRates(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	payload, cacheStatus, err := app.cacheRatesSnapshot.read(request.Context(), app.lifecycle, app.now, statusCacheTTL,
		10*time.Second, "gpt cache rates", func(ctx context.Context, measuredAt time.Time) (CacheRatesPayload, error) {
			nowTs := measuredAt.Unix()
			groups, _ := gptCacheTokenGroups(app.pipelines)
			rows, err := app.history.CacheUsageHourly(ctx, groups, nowTs-25*3600, nowTs+1)
			if err != nil {
				return CacheRatesPayload{}, err
			}
			return buildCacheRatesPayload(app.pipelines, rows, nowTs), nil
		})
	if request.Context().Err() != nil {
		return
	}
	if err != nil {
		writeJSON(writer, http.StatusServiceUnavailable, CacheRatesResponse{Success: false, Message: "缓存率统计暂时不可用"})
		return
	}
	writer.Header().Set("X-Service-Status-Cache", cacheStatus)
	writeJSON(writer, http.StatusOK, CacheRatesResponse{Success: true, Data: payload})
}

func (app *App) handleHealth(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	if err := app.history.Ping(ctx); err != nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]any{"ok": false, "database": "unavailable"})
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true, "database": "read-only", "scheduler_enabled": app.schedulerEnabled})
}

func (app *App) handleIndex(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path != "/" && request.URL.Path != "/service-status" && request.URL.Path != "/service-status/" {
		http.NotFound(writer, request)
		return
	}
	if app.publicDir == "" {
		http.NotFound(writer, request)
		return
	}
	http.ServeFile(writer, request, filepath.Join(filepath.Clean(app.publicDir), "index.html"))
}

func (app *App) handleSourceArchive(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path != "/source.tar.gz" || app.publicDir == "" {
		http.NotFound(writer, request)
		return
	}
	http.ServeFile(writer, request, filepath.Join(filepath.Clean(app.publicDir), "source.tar.gz"))
}

func (app *App) assetsHandler() http.Handler {
	if app.publicDir == "" {
		return http.NotFoundHandler()
	}
	assetsDir := filepath.Join(filepath.Clean(app.publicDir), "assets")
	files := http.StripPrefix("/assets/", http.FileServer(http.Dir(assetsDir)))
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/") {
			http.NotFound(writer, request)
			return
		}
		files.ServeHTTP(writer, request)
	})
}

func requireInternalDirect(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Forwarded-For") != "" ||
			request.Header.Get("X-Real-IP") != "" ||
			request.Header.Get("X-Forwarded-Proto") != "" ||
			request.Header.Get("X-Forwarded-Host") != "" {
			writeJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": "Forbidden"})
			return
		}
		addrPort, err := netip.ParseAddrPort(request.RemoteAddr)
		if err != nil {
			writeJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": "Forbidden"})
			return
		}
		addr := addrPort.Addr().Unmap()
		if !addr.IsLoopback() && !addr.IsPrivate() {
			writeJSON(writer, http.StatusForbidden, map[string]any{"success": false, "message": "Forbidden"})
			return
		}
		next(writer, request)
	}
}

func writeJSON(writer http.ResponseWriter, statusCode int, body any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(statusCode)
	if err := json.NewEncoder(writer).Encode(body); err != nil {
		slog.Warn("write JSON response", "error", err)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "same-origin")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'")
		next.ServeHTTP(writer, request)
	})
}

func verifyPublicDirectory(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	indexPath := filepath.Join(filepath.Clean(path), "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		return errors.New("SERVICE_STATUS_PUBLIC_DIR does not contain index.html")
	}
	return nil
}
