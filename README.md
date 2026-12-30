# AI Service Status

独立的 AI API 服务状态监控站，包含 **Go 后端**（主动流式探针、快照缓存、脱敏公开 API）与 **React 19 + Tailwind CSS v4 前端**（浅色/深色玻璃拟态主题、按厂商分组、延迟与缓存命中率趋势）。可独立运行，也可配合兼容 OpenAI / NewAPI 的网关通过只读 PostgreSQL 聚合历史流量与缓存率。

> **开源审查说明**：本仓库仅包含应用程序源代码、示例配置与测试，不包含任何生产监控数据、真实 API 地址、API 令牌、数据库凭据或私有部署记录。

## 功能特性

- **多种探测与聚合模式**：
  - `service-line`：流式发送极短算式请求（`chat/completions`），收到正确数值即判成功，避免兼容网关未及时关闭 SSE 导致误报超时；支持 `probe_models` 多模型轮换与 `probe_extra_body` 扩展参数。
  - `entry` / `api-health`：HTTP 健康检查（`api-health` 将 `200`/`401`/`403` 视为鉴权入口存活）。
  - `traffic-log`：按只读 `logs` 表聚合生图等真实流量可用性（自动排除客户端主动断连）。
- **默认脱敏的公开接口**：
  - `GET /api/public_status`：浏览器端专用，仅返回状态、可用率、耗时与是否有数据（`has_data` / `has_metrics`），**不暴露原始请求量、成功/失败数或探针样本数**。
  - `GET /api/cache_rates`：仅返回 GPT 分组 `6h` / `12h` / `24h` 加权缓存命中率百分比与小时趋势，不暴露原始 Token 数量。
  - `GET /api/service_status` 与 `GET /api/home_overview`：仅允许本机/内网直连且拒绝携带代理转发头（`X-Forwarded-*` / `X-Real-IP`），防止公网误暴露内部统计。
  - `GET /healthz` / `GET /health`：容器存活检查。
- **高稳定性与平滑刷新**：
  - 后台单飞（singleflight）合并刷新快照，刷新期间继续返回仍有效的上一份快照（响应头标记 `X-Service-Status-Cache: stale`）。
  - 探针结果追加写入 `$SERVICE_STATUS_DATA_DIR/probes-YYYY-MM-DD.jsonl`；进程收到 `SIGINT`/`SIGTERM` 时先停止新调度并等待在途探针落盘。
- **只读数据库安全边界**：连接 NewAPI PostgreSQL 时强制开启 `default_transaction_read_only=on` 与 `statement_timeout=10000`；不配置 `SERVICE_STATUS_DATABASE_URL` 时自动回退为纯本地 JSONL 模式。

## 目录结构

```text
.
├── backend/                  # Go 状态 API、主动探针、调度器与单元测试
├── web/                      # React 19 + Rsbuild + Tailwind v4 状态页前端
├── config/
│   └── pipelines.example.json # 脱敏示例管线配置（复制为 pipelines.json 使用）
├── ops/
│   └── package_source.py     # AGPL-3.0 对应源码打包脚本（自动排除密钥与数据）
├── .env.example              # 环境变量模板
├── compose.yml               # 最小权限只读容器编排示例
└── LICENSE                   # GNU Affero General Public License v3
```

## 快速开始

### 1. 准备配置与密钥

```bash
cp .env.example .env
cp config/pipelines.example.json config/pipelines.json
```

编辑 `.env`（建议权限 `600`）填入监控专用 API Key 与目标地址；编辑 `config/pipelines.json` 配置需要探测的模型管线（凭据仅通过 `key_env` 引用环境变量名，勿写入 JSON）。

### 2. 构建前端与对应源码包

```bash
cd web
bun install --frozen-lockfile   # 或 npm install
bun run typecheck
bun run test
bun run build
cd ..

mkdir -p public
cp -r web/dist/* public/
python3 ops/package_source.py public/source.tar.gz
```

### 3. 本地运行或测试后端

```bash
cd backend
go test -race ./...
go vet ./...
go build ./...
```

### 4. Docker Compose 部署

```bash
mkdir -p data
docker compose up -d --build
curl -s http://127.0.0.1:3011/healthz
```

容器默认以非 root 用户（`65532:65532`）、`read_only: true`、`cap_drop: [ALL]`、`no-new-privileges:true` 运行，仅绑定 `127.0.0.1:3011`。生产环境建议前置 Nginx/Caddy 反向代理并开启 HTTPS。

## 管线配置字段说明

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `display_name` | 是 | 页面展示名称 |
| `group_name` | 是 | 管线唯一标识 |
| `kind` | 是 | `service-line`、`entry`、`api-health` 或 `traffic-log` |
| `probe_model` | `service-line` | 主探测模型名（若配置 `probe_models`，须为其首项） |
| `probe_models` | 否 | 轮换探测模型列表，按 `probe_interval_seconds` 依次轮换 |
| `legacy_probe_models` | 否 | 历史模型别名，合并旧探针记录 |
| `base_url_env` | 否 | 目标基地址环境变量名（`service-line` 默认 `SERVICE_STATUS_PROBE_BASE_URL`） |
| `key_env` | `service-line` | API Key 环境变量名 |
| `probe_path` | `entry`/`api-health` | GET 健康检查路径，如 `/api/status` |
| `probe_max_tokens` | 否 | 输出上限（`1–128`） |
| `probe_temperature` | 否 | 可选采样温度；留空时不发送该字段 |
| `probe_extra_body` | 否 | 附加请求体字段（不覆盖核心探针字段） |
| `probe_interval_seconds` | 否 | 自定义探测间隔（须为调度周期倍数且整除短窗口） |
| `actual_group_names` | 否 | 历史日志/能力查询对应的实际分组名列表 |
| `token_group_names` | 否 | 缓存命中率统计对应的令牌分组名列表 |
| `traffic_models` | `traffic-log` | 流量日志聚合的模型名列表 |

## 许可证与致谢

本项目基于 [GNU Affero General Public License v3 (AGPL-3.0)](./LICENSE) 开源，前端部分衍生自 QuantumNous 维护的 NewAPI 服务状态模块（详见 [web/NOTICE.md](./web/NOTICE.md)）。如对外提供网络服务，请按 AGPL-3.0 保留许可证并在 `/source.tar.gz` 提供对应的完整源码包。
