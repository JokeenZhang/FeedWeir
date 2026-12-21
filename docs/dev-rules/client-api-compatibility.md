# 跨端 API 兼容契约（Server ↔ Web / Desktop / HarmonyOS）

> **状态**：`authoritative`（现行工程契约，与 OpenSpec 变更 `client-foundation-api` 对齐）
> **读取时机**：修改 `internal/api/`、`internal/auth/`、`internal/media/`、`internal/db/schema.go` 同步表或任意客户端网络/鉴权代码之前。

## 1. 双轨鉴权（Cookie + Bearer 设备令牌）

- **Web PWA**：继续使用同源 `feedweir_session` Cookie 会话。
- **桌面端、鸿蒙原生端与外部 MCP 客户端**：使用 `Authorization: Bearer <token>` 设备/个人令牌（客户端经 `POST /api/auth/login` 签发，MCP / CLI 令牌经 `POST /api/auth/tokens` 签发，支持 `client_type = "mcp"` 并在 `/api/auth/tokens` 独立吊销）。其中 `client_type = "mcp"` 令牌遵循最小权限原则，服务端严格限定仅可访问 `/api/mcp`，访问其他 REST / Admin / Media 路由均被拒绝（防止绕过 `mcp_write_enabled` 自我提权）。
- **统一撤销边界**：`users.disabled` 置位或用户改密时，必须同时使 Cookie 会话与全部 Bearer 令牌（含 MCP 令牌）失效。

## 2. CSRF 豁免与 CORS 边界

- `withSameOriginCheck` **仅**对显式携带 `Authorization: Bearer` 头的请求放行跨源写操作。
- 纯 Cookie 请求必须保留严格同源 CSRF 校验，不得放宽。
- 跨源白名单仅通过可选环境变量 `FEEDWEIR_CORS_ORIGINS` 显式配置。

## 3. 多用户感知的媒体双层鉴权

- **主路径**：客户端请求拦截（桌面自定义协议 / 鸿蒙 `ArkWeb.onInterceptRequest`）注入 `Authorization: Bearer`。
- **兜底路径**：短期只读 HMAC 签名（`POST /api/media/sign` 与内部密钥 `media_hmac_secret`）；验签必须联动 `users.disabled` 状态校验。

## 4. 按用户隔离的增量同步契约

- `entries` 维护 `updated_at` 与单调递增 `sync_seq`；所有文章写入、删除、归档与过期清理路径须在同一事务内原子推进 `sync_seq`。
- `sync_meta` 与 `deleted_entries` 墓碑表严格按 `user_id` 隔离。
- 同步接口入口：`/api/sync/bootstrap`、`/api/sync/changes`、`/api/sync/mutations` 与轻量列表 `GET /api/entries?omit_content=true`。

## 5. 向后兼容红线

- **只增不破**：新增响应字段默认可选且保持旧语义；禁止直接删除或重命名现有客户端依赖的 JSON 字段与路由。
- **变更同步**：修改鉴权、媒体签名、墓碑或 `sync_seq` 语义时，须在同一轮改动内同步更新本文件与对应 `openspec/specs/`（或在飞变更）。
