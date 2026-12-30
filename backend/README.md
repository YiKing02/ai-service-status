# Independent service-status backend

This service owns the public status API and probe scheduler without importing or rebuilding NewAPI.

## Runtime contract

- `GET /api/service_status?window=24h` keeps the existing JSON response shape.
- `GET /api/home_overview` preserves the NewAPI model/vendor overview and replaces pipeline statistics with this service's hour buckets. The upstream defaults to the NewAPI container address, bypassing the public Nginx routes.
- `GET /healthz` is the primary container health endpoint (`/health` is an alias).
- `/`, `/service-status`, `/service-status/`, `/assets/*`, and `/source.tar.gz` are the only static routes.
- The NewAPI PostgreSQL connection is forced to `default_transaction_read_only=on`; only historical `logs` and `abilities` rows are queried.
- New probe samples are appended to `$SERVICE_STATUS_DATA_DIR/probes-YYYY-MM-DD.jsonl`; reads scan only the relevant UTC days. Earlier daily files are retained.

Required runtime settings:

| Name | Purpose |
| --- | --- |
| `SERVICE_STATUS_CONFIG` | External pipeline JSON path |
| `SERVICE_STATUS_DATABASE_URL` | Read-only NewAPI PostgreSQL DSN |
| `SERVICE_STATUS_DATA_DIR` | Writable probe persistence directory |
| `SERVICE_STATUS_PUBLIC_DIR` | Frontend dist directory |
| `SERVICE_STATUS_LISTEN_ADDR` | Listen address; defaults to `:8080` |
| `SERVICE_STATUS_SCHEDULER_ENABLED` | Set `false` for a no-probe baseline run |
| `SERVICE_STATUS_PROBE_HANDOFF_AT` | Optional Unix timestamp of the previous scheduler's stop. Each period waits one configured interval from that timestamp before its first probe. |
| `SERVICE_STATUS_NEWAPI_BASE_URL` | Public overview upstream; defaults to `http://newapi:3000` |

Pipeline secrets are referenced by each JSON entry's `key_env`; secret values stay in environment variables. The scheduler records `1h` samples every 120 seconds and `24h` samples every 7200 seconds. Image pipelines only aggregate existing traffic logs.

For a service line with `probe_models` (for example `["grok-4.6", "grok-4.7"]`), the scheduler sends a single probe at each configured `probe_interval_seconds` slot and rotates through the list, starting with `probe_model`; persisted records keep the selected model and the rotation continues across restarts. The public pipeline aggregates all active models and legacy aliases.

Run checks with:

```sh
go test ./...
go vet ./...
go build ./...
```
