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
- 标记已读水位与过滤（向后兼容增量字段）：`POST /api/entries/mark-read` 可选接收 `before`（RFC3339 时间水位，服务端钳制不超过 `now + 5m` 并统一规范化对比）、`published_before`（RFC3339 / RFC3339Nano 发布时间上界，拒绝超过 `now + 5m`，且禁止与非空 `entry_ids`、`scope="today"` 或 `since` 同传；仅在无 `entry_ids` 时校验 `scope` 白名单并保留 `""` 等同 `"all"`，以及 `feed`/`folder`/`tag` 的 `target_id > 0`）与 `q`（搜索过滤条件）。在线 `mark-read` 解耦过滤水位与 LWW 写入时间，逐条单调递增写 `read_updated_at = max(nowUTC, existing+1s)`，并只增不破返回 `marked_count`、`undoable`、`marked_entry_ids`（仅 `1..2000` 全量返回，`0` 或 `> 2000` 为 `undoable: false` 且省略截断数组）与 `server_time`；`POST /api/sync/mutations` 的 `mark_scope_read` 仍保留以 `client_ts` 作为 `before` 水位与 `read_updated_at` 写入时间。旧版客户端不传这些字段或仅读取 `ok` 仍保持原行为。
- 批量恢复未读接口：`POST /api/entries/mark-unread`（挂于 `priv` 路由，受 Cookie + Bearer 双轨鉴权及同源 CSRF 保护，拦截 `mcp` / `clipper` 令牌返 `403`）接收 `entry_ids`（先验原始长度 `1..2000` 与全正整数再查重），按 `user_id` 严格隔离、每块最多 500 条单事务恢复已读条目，逐条单调递增写入 `read_updated_at = max(nowUTC, existing+1s)` 并原子推进 `sync_seq`，返回 `{ ok: true, restored_count, server_time }`；无命中（含跨用户或已删除 ID）返回 `200` 与 `restored_count: 0` 且不推进 `sync_seq`。
- 能力位声明：`GET /api/sync/bootstrap` 只增不破附带可选字段 `capabilities: { mark_read_published_before: true, mark_unread: true, markdown_export: true, cross_feed_dedup: true }`；新版客户端连接缺失对应字段的旧服务端时须禁用按发布时间标已读、Markdown 轻量导出或跨源严格 URL 去重开关并平滑降级旧版响应。
- 跨源严格 URL 去重用户设置：`userSettingDefaults()` 新增用户级设置 `cross_feed_dedup_enabled`（默认 `"false"`，`PUT /api/settings` 仅允许 `"true"` / `"false"`，非法值返 `400`）；内部列 `entries.canonical_url_hash` 不暴露于 `db.Entry` JSON 响应中。新入库条目始终写入严格规范链接 SHA-256 摘要（不剥离前导 `www.`、拦截裸首页与超 8192 字节），开启后仅在 7 天入库窗口（`entries.created_at`）内命中同用户其他常规源（非低噪、非退订、非虚拟、未折叠）且未命中 `ReadLater`/`PinMedia`/`Tags` 规则时自动标已读（不折叠、不删除；若自定义已读保留天数短于未读，无保护重复条目将按已读周期清理）。
- 单篇与批注 Markdown 轻量导出（挂于 `priv` 路由，受 Cookie + Bearer 双轨鉴权，拦截 `mcp` / `clipper` 令牌返 `403`，日志仅记录脱敏元数据，禁止记录 `q` 明文与批注正文）：
  - `GET /api/entries/{id}/markdown`（支持数字 `id` 与 `public_id`，共用 `resolveEntryIDParam`：跨类型 `f...` 或篡改/跨用户 `p...` 统一返 `404`，非法或 `<= 0` 数字 ID 返 `400`）：支持 `mode=full|highlights`（默认 `full`，非法值返 `400`）与 `download=1|true`；响应固定 `Content-Type: text/markdown; charset=utf-8`、`Cache-Control: private, no-store`、`X-Content-Type-Options: nosniff`，下载模式附带双格式 `Content-Disposition`（ASCII `filename` + RFC 5987 `filename*`）；采用便携脱敏渲染模式（DOM 剥离站内/代理/签名/私网/危险协议图片与链接，跳过 `<pre>`/`<code>`），`zip_relative` 离线归档导出保持零回归；0 条划线时 `highlights` 模式仍返回 `200` 与空态提示。
  - `GET /api/annotations/export`（可选 `format=markdown`、`q`）：非法 `format` 返 `400`；单次短查询按 `(updated_at DESC, id DESC) LIMIT 2001` 预取快照 ID 后分批按 ID 加载（严格按 `user_id` 隔离，评论查询同步显式绑定 `user_id`），最多导出 2000 条并按文章最新更新时间分组输出；超限时设置 `X-Export-Truncated: true` 并在文末追加截断提示；`withCORS` 的 `Access-Control-Expose-Headers` 扩展为 `X-Request-Id, X-Export-Truncated, Content-Disposition`，Tauri 桌面端帧协议同步透传上述响应头。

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
