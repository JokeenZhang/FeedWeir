# 跨端 API 兼容契约（Server ↔ Web / Desktop / HarmonyOS）

> **状态**：`authoritative`（现行工程契约，与 OpenSpec 变更 `client-foundation-api` 对齐）
> **读取时机**：修改 `internal/api/`、`internal/auth/`、`internal/media/`、`internal/db/schema.go` 同步表或任意客户端网络/鉴权代码之前。

## 1. 双轨鉴权（Cookie + Bearer 设备令牌）

- **Web PWA**：继续使用同源 `feedweir_session` Cookie 会话。
- **桌面端、鸿蒙原生端、外部 MCP 客户端与网页剪藏**：使用 `Authorization: Bearer <token>` 设备/个人令牌（客户端经 `POST /api/auth/login` 签发，MCP / Clipper / CLI 令牌经 `POST /api/auth/tokens` 签发并在 `/api/auth/tokens` 独立吊销）。其中 `client_type = "mcp"` 严格限定仅可访问 `/api/mcp`，`client_type = "clipper"` 严格限定仅可访问 `POST /api/clip`；访问其他 REST / Admin / Media 路由均被拒绝，遵循最小权限原则。
- **统一撤销边界**：`users.disabled` 置位或用户改密时，必须同时使 Cookie 会话与全部 Bearer 令牌（含 MCP 与 Clipper 令牌）失效。

## 2. CSRF 豁免与 CORS 边界

- `withSameOriginCheck` **仅**对显式携带 `Authorization: Bearer` 头的请求放行跨源写操作。
- 纯 Cookie 请求必须保留严格同源 CSRF 校验，不得放宽。
- 跨源白名单仅通过可选环境变量 `FEEDWEIR_CORS_ORIGINS` 显式配置。
- 例外：最小权限接口 `/api/clip` 额外放行无凭据（不返回 `Access-Control-Allow-Credentials`）的 `POST` / `OPTIONS` CORS 预检（`Access-Control-Allow-Origin: *`），仅配合显式 `Authorization: Bearer` 供浏览器 Bookmarklet 使用，纯 Cookie 跨源写请求仍被同源校验拦截。

## 3. 多用户感知的媒体双层鉴权

- **主路径**：客户端请求拦截（桌面自定义协议 / 鸿蒙 `ArkWeb.onInterceptRequest`）注入 `Authorization: Bearer`。
- **兜底路径**：短期只读 HMAC 签名（`POST /api/media/sign` 与内部密钥 `media_hmac_secret`）；验签必须联动 `users.disabled` 状态校验。
- **归属隔离**：`/api/media/asset/...` 与 `POST /api/media/sign`（针对 `/api/media/asset/...`）均须校验当前用户拥有对应 `feed-<id>` 或名下文章引用了该资产路径；越权请求在签名接口返回 `403`、在读取接口返回 `404`（避免存在性探测）。

## 4. 按用户隔离的增量同步契约

- `entries` 维护 `updated_at` 与单调递增 `sync_seq`；所有文章写入、删除、归档与过期清理路径须在同一事务内原子推进 `sync_seq`。
- 例外：`PATCH /api/entries/{id}` 仅传入 `opened: true` 记录首次打开时间 `entries.opened_at` 与最近打开时间 `entries.last_opened_at`（分别用于订阅源健康度统计与「最近阅读」`scope=history` 排序）时，刻意不推进 `sync_seq` 与 `updated_at`，避免触发客户端多余增量拉取。
- 列表与标已读增量范围：`GET /api/entries` 新增 `scope=today`（支持可选 `since` RFC3339 时间下界，默认最近 24 小时，仅包含活跃未折叠文章）与 `scope=history`（按 `COALESCE(last_opened_at, opened_at) DESC` 排序，严格按 `user_id` 隔离）；`POST /api/entries/mark-read` 同步支持 `scope="today"` 及可选 `since`（RFC3339）。
- `sync_meta` 与 `deleted_entries` 墓碑表严格按 `user_id` 隔离。
- 同步接口入口：`/api/sync/bootstrap`、`/api/sync/changes`、`/api/sync/mutations` 与轻量列表 `GET /api/entries?omit_content=true`。
- 标记已读水位与过滤（向后兼容增量字段）：`POST /api/entries/mark-read` 可选接收 `before`（RFC3339 时间水位，服务端钳制不超过 `now + 5m` 并统一规范化对比）与 `q`（搜索过滤条件）；`POST /api/sync/mutations` 的 `mark_scope_read` 自动以 `client_ts` 作为 `before` 水位执行 LWW 边界保护。旧版客户端不传这些字段仍保持原行为。

## 5. 跨端接续与规范链接定位契约（`GET /api/locate`、`POST /api/share-links` 与 `last_workspace_state`）

- **不透明短 hash `public_id`（方案 1，零表迁移）**：`Entry` 与 `Feed` 响应只增不破地附带可选字段 `public_id`（11 位固定格式：`p` + 10 位 base62 表示文章，`f` + 10 位 base62 表示订阅源）。由实例内部密钥 `public_id_secret`（`GetOrCreateInternalSecret`）对 `(id, 20-bit user_id 绑定 HMAC 标签)` 执行 4 轮 29-bit Feistel 置换编码；`GET /api/entries/{id}` 与 `GET /api/locate` 同时支持 `public_id` 与旧数字 `id`，跨用户/篡改/跨类型 `public_id` 统一返回 `404` 或 `200 not_found`；内部同步与 REST 主键仍保持数字 `id` 以保证向后兼容。
- **统一短链与定位接口**：
  - `POST /api/share-links`：需登录且校验归属（`entry_id` 须属当前用户，`feed_id` 须为当前用户活跃非虚拟源）；生成不可枚举的 8 位 base62 随机短码写入 `share_links` 表（只存规范化 `article_url`/`feed_url`/`title`/`pos`/`quote`，不存正文），同参数同用户去重复用，返回 `{ code, type, http_path: "/s/<code>", deep_link: "feedweir://s/<code>" }`。
  - `GET /api/locate`：沿用 Cookie 与 `Authorization: Bearer` 双轨鉴权，支持 `code`（优先解析 `share_links`）或直传 `type`（`entry` | `feed`，默认 `entry`）、`entry_id` / `entry`、`feed_id` / `feed`、`u` / `url` 与 `f` / `feed_url`。
- **严格多用户隔离**：所有文章与订阅源查询均强绑定当前认证用户的 `user_id`；解析他人创建的 `code` 时**绝不**将创建者的 `source_entry_id` / `source_feed_id` 传入查询，仅在接收者本人库内按规范链接匹配；传入他人的 `entry_id` 或 `feed_id` 同样不泄露存在性。
- **响应状态枚举**：返回 `status`（`matched_entry` | `matched_feed` | `matched_feed_only` | `not_found`）、`match_by`（`entry_id` | `canonical_url` | `feed_id` | `canonical_feed_url`）以及按需附带的 `entry`、`feed`、`article_url`、`feed_url`、`title`、`pos`、`quote`。
- **日志脱敏**：定位与短链日志仅记录经 `applog.RedactURL` 脱敏后的站点主机信息，严禁记录原始敏感查询参数或令牌。
- **`last_workspace_state` 扩展字段（向后兼容）**：`user_settings.last_workspace_state` 最大长度由 `1024` 字节扩至 `2048` 字节，在既有 `scope` / `target_id` / `entry_id` / `updated_at` 基础上允许附带可选字段：`scroll_ratio`（`[0, 1]` 有限浮点）、`read_mode`（`""` | `feed` | `fulltext` | `embed`）、`device_id`（`<= 64` Unicode 字符）、`device_label`（`<= 64` Unicode 字符）、`entry_title`（`<= 240` Unicode 字符），禁止 ASCII 控制字符；旧版客户端忽略新增字段仍可正常读写。

## 6. 向后兼容红线

- **只增不破**：新增响应字段默认可选且保持旧语义；禁止直接删除或重命名现有客户端依赖的 JSON 字段与路由。
- **变更同步**：修改鉴权、媒体签名、墓碑或 `sync_seq` 语义时，须在同一轮改动内同步更新本文件与对应 `openspec/specs/`（或在飞变更）。
