# 跨端阅读接续与规范链接分享设计与实现说明

> **文档状态**：参考（对应 2026-12-23 完成的体验改进项 5 四端闭环实现）
> **编写日期**：2026-12-23
> **执行者**：Antigravity
> **关联契约**：[client-api-compatibility.md](dev-rules/client-api-compatibility.md)

## 1. 目标与核心概念

为了解决自托管多端阅读与多用户内部分享时的两类高频断层，本项目落地了两套共用同一套定位协议的能力：

1. **跨端接续（Handoff / Deep Link）**：同一用户在 Web、Tauri 桌面端与 HarmonyOS 原生端之间无缝接续当前文章与阅读位置。既支持主动复制/扫码打开 `feedweir://open` 或 `/open` 链接，也支持通过同步接口自动感知其他设备写入的 `last_workspace_state` 并弹出「来自某设备的阅读接续」横幅。
2. **规范链接匹配与站内分享（Canonical URL Matching / Share Link）**：用户间或跨订阅库分享时，直接暴露数据库自增 ID（`entry_id` / `feed_id`）会因多用户严格隔离或库内未同步而失效。因此分享链接同时携带规范化后的原文地址（`u`）与订阅源地址（`f`），接收端统一经 `GET /api/locate` 在**当前认证用户自己的库内**按优先级定位，避免越权泄密并提供明确的回退动作。

## 2. 总体架构与端到端流程

```mermaid
sequenceDiagram
    participant Src as "源端 (Web / Desktop / HarmonyOS)"
    participant Server as "Go 服务端 (/api/locate 与同步)"
    participant Dst as "目标端 (Web / Desktop / HarmonyOS)"

    Src->>Src: "生成短链 /s/code 或极简深链 feedweir://post/id (含 QR 码)"
    Src->>Server: "POST /api/share-links (生成 8 位随机短码) / 写入 last_workspace_state"
    alt "主动深链或分享链接打开"
        Dst->>Dst: "解析参数 (code / post / feed / open)"
        Dst->>Server: "GET /api/locate (Cookie 或 Bearer, 强绑定 user_id)"
    else "自动跨端接续提醒"
        Dst->>Server: "拉取同步变更并对比 updated_at 与 device_id"
        Dst->>Dst: "展示接续横幅或浮层卡片 (用户确认后打开)"
    end
    Server->>Server: "按 ID -> 规范 URL -> 订阅源顺序隔离查询"
    Server-->>Dst: "返回 matched_entry / matched_feed / matched_feed_only / not_found"
    alt "命中文章或订阅源"
        Dst->>Dst: "打开目标内容并按 pos/scroll_ratio 或 quote 恢复位置"
    else "未命中文章"
        Dst->>Dst: "展示回退面板 (刷新重查 / 一键订阅 / 剪藏到稍后阅读 / 浏览器打开)"
    end
```

## 3. 统一协议、短链方案与地址栏规范

系统采用「**掘金式极简地址栏 + 混合短链**」设计，在缩短链接与二维码密度的同时严格守住多用户隔离红线：

- **浏览器地址栏 URL**：
  - 文章页面：`<server_origin>/post/<public_id>`（11 位 `p` 前缀不透明短 hash，如 `/post/p0a7Kp2m9Xq`，不再暴露数据库自增 ID、`?scope=...&target=...` 或 `#原文URL`）。
  - 订阅源页面：`<server_origin>/feeds/<public_id>`（11 位 `f` 前缀不透明短 hash，如 `/feeds/f9m4Nq8vR2a`）。
  - 向后兼容：继续解析旧的 `/post/:id`、`/entries/:id`、`?entry=:id`、`/feeds/:id` 与 `/open?...`。
- **本人跨端接续极简深链（零写库、不露自增 ID）**：
  - 文章接续：`feedweir://post/<public_id>`（附带进度时为 `feedweir://post/<public_id>?p=<0..100>`）
  - 订阅源接续：`feedweir://feed/<public_id>`
- **站内跨用户 / 带摘录随机短链（`share_links` 表）**：
  - HTTP 短链：`<server_origin>/s/<code>`（`code` 为 `crypto/rand` 生成的 8 位 base62 随机码，不可枚举，同参数同用户去重）
  - 原生深链：`feedweir://s/<code>`
  - 跨实例兜底：分享弹窗提供「复制原文链接（跨实例分享兜底）」辅助按钮；服务端短链不可用时自动退回紧凑型 `/open?...`。
- **旧版兼容定位入口（`/open` 与 `feedweir://open`）**：仍支持以下完整查询参数：

| 参数名 | 别名 | 说明 | 校验与边界 |
| --- | --- | --- | --- |
| `code` | 无 | 8 位随机短码（`6..16` 位字母数字） | 服务端从 `share_links` 读取元信息；仅当请求者为创建者时才传内部 ID |
| `type` | 无 | 定位类型：`entry` 或 `feed` | 默认 `entry`；无文章参数但含源参数时自动推断为 `feed` |
| `entry` | `entry_id` | 源端文章标识 | 支持 11 位 `p` 前缀 `public_id` 或旧正整数；服务端仅在当前 `user_id` 下查找 |
| `feed` | `feed_id` | 源端订阅源标识 | 支持 11 位 `f` 前缀 `public_id` 或旧正整数；服务端仅在当前 `user_id` 活跃源下查找 |
| `u` | `url` | 原文 HTTP/HTTPS 地址 | 拒绝非 `http(s)` 与控制字符；服务端经 `db.NormalizeClipURL` 规范化 |
| `f` | `feed_url` | 订阅源 HTTP/HTTPS 地址 | 排除 `feedweir://` 虚拟源；用于未命中文章时定位源或一键订阅 |
| `t` | `title` | 标题提示 | 截断展示用，不作为权限或匹配依据 |
| `pos` | `p` | 阅读进度百分比（`0`–`100`） | 解析后钳制至 `[0, 100]` |
| `quote` | 无 | 摘录/高亮定位文本 | 截断后供前端高亮定位；若同时存在 `quote` 与 `pos`，优先滚动至高亮 |

安全约束：

- 拒绝含控制字符（`\r`、`\n`、`\x00`）的链接及非 `http(s)` 的外链目标。
- Tauri 桌面端 `sanitize_deep_link_url` 与前端 `openDeepLinkURL` 仅放行合法格式的 `feedweir://post/<public_id|id>`、`feedweir://feed/<public_id|id>`、`feedweir://s/<code>`、`feedweir://open`（以及桌面宿主放行的 `http(s)://.../s/<code>`、`/post/<public_id|id>`、`/feeds/<public_id|id>`、`/open?...`），长度限制 `<= 4096`。
- `share_links` 仅在用户显式点击分享时写入定位元信息（不存文章正文），按创建者保留最近 2000 条自动裁剪；任何用户不能为他人 `entry_id` / `feed_id` 创建短链。

## 4. 服务端匹配策略与多用户隔离

### 4.1 `GET /api/locate` 与 `internal/db/locate.go`

所有 SQL 查询均显式附带 `user_id = ?`，确保跨用户请求绝不会读取他人文章/订阅源或泄露其 ID 是否存在：

- **`type=feed`**：
  1. 先按 `feed_id` 查当前用户的活跃订阅源（`unsubscribed_at IS NULL`）。
  2. 未命中再调用 `FindFeedByURLForUser`：优先匹配 `CanonicalFeedURLKey(feed_url)`，其次匹配忽略 `http/https` 协议差异的 `feed_url` 规范键，最后兜底匹配 `CanonicalFeedURLKey(site_url)`。
  3. 仍未命中返回 `not_found` 与规范化 `feed_url`。
- **`type=entry`**：
  1. 先按 `entry_id` 调用 `GetEntryForUser(ctx, user.ID, entryID)`。
  2. 未命中（包含他人文章 ID 的情况）再调用 `FindEntryByURLForUser(ctx, user.ID, normArticleURL)`：先做原始/规范/尾斜杠切换后的 URL 与 GUID 精确匹配，再用 `escapeSQLLike` 转义后的 `host+path` 前缀召回最多 50 条候选并逐条比对 `CanonicalEntryMatchKey`（去追踪参数、去默认端口 `:80`/`:443`、去 fragment、忽略协议与尾斜杠）。
  3. 仍未命中文章时，尝试按 `feed_id` 或 `normFeedURL` 匹配当前用户活跃订阅源；命中则返回 `matched_feed_only`（提示源已订阅但库内暂无此文）。
  4. 否则返回 `not_found`。

日志通过 `applog.RedactURL` 只输出主机级脱敏信息，配合 `applog.RequestID` 追踪单次定位。

### 4.2 `last_workspace_state` 扩展校验

[internal/db/schema.go](../internal/db/schema.go) 将 `last_workspace_state` 最大长度放宽到 `2048` 字节，并校验新增可选字段：

- `scroll_ratio`：必须为 `0` 到 `1` 之间的有限浮点数。
- `read_mode`：仅允许 `""`、`feed`、`fulltext`、`embed`。
- `device_id`、`device_label`：长度不超过 `64` 字符，禁控制字符。
- `entry_title`：长度不超过 `240` 字符，禁控制字符。

## 5. 四端实现落点

| 端 | 关键文件 | 主要职责 |
| --- | --- | --- |
| Go 服务端 | [internal/db/public_id.go](../internal/db/public_id.go)、[internal/db/locate.go](../internal/db/locate.go)、[internal/db/schema.go](../internal/db/schema.go)、[internal/api/handlers_entry.go](../internal/api/handlers_entry.go)、[internal/api/handlers_feed.go](../internal/api/handlers_feed.go)、[internal/api/handlers_locate.go](../internal/api/handlers_locate.go)、[internal/api/router.go](../internal/api/router.go)、[internal/api/locate_test.go](../internal/api/locate_test.go) | 58-bit `user_id` 绑定 HMAC + 4 轮 Feistel `public_id` 编解码（零迁移）、`share_links` 随机短码、`POST /api/share-links`、`GET /api/locate` 与 `GET /api/entries/{id}` 双格式兼容 |
| Web / Desktop 共享前端 | [web/src/utils/handoff.ts](../web/src/utils/handoff.ts)、[web/src/utils/qrcode.ts](../web/src/utils/qrcode.ts)、[web/src/utils/urlSync.ts](../web/src/utils/urlSync.ts)、[web/src/api/client.ts](../web/src/api/client.ts)、[web/src/platform/bridge.ts](../web/src/platform/bridge.ts)、[web/src/components/ShareHandoffModal.tsx](../web/src/components/ShareHandoffModal.tsx)、[web/src/components/LocateFallbackModal.tsx](../web/src/components/LocateFallbackModal.tsx)、[web/src/components/ArticleReader.tsx](../web/src/components/ArticleReader.tsx)、[web/src/components/Sidebar.tsx](../web/src/components/Sidebar.tsx)、[web/src/components/EntryList.tsx](../web/src/components/EntryList.tsx)、[web/src/App.tsx](../web/src/App.tsx) | 极简 `/post/:id` 地址栏与 `/s/:code` 路由、定位 URL 编解码、零依赖离线 QR 码（V1–V14）、分享短链/扫码/粘贴定位弹窗、未命中回退弹窗、阅读进度节流上报与恢复、跨端自动接续横幅与桌面深链监听 |
| Tauri v2 桌面端宿主 | [clients/desktop/src-tauri/Info.plist](../clients/desktop/src-tauri/Info.plist)、[clients/desktop/src-tauri/src/lib.rs](../clients/desktop/src-tauri/src/lib.rs) | 注册 macOS `feedweir://` URL Scheme，处理启动参数与 macOS/iOS `RunEvent::Opened`，经 `sanitize_deep_link_url` 校验（支持 `post`/`feed`/`s`/`open`）并投递给前端 |
| HarmonyOS 原生端 | [clients/harmonyos/entry/src/main/module.json5](../clients/harmonyos/entry/src/main/module.json5)、[clients/harmonyos/entry/src/main/ets/model/Types.ets](../clients/harmonyos/entry/src/main/ets/model/Types.ets)、[clients/harmonyos/entry/src/main/ets/network/ApiClient.ets](../clients/harmonyos/entry/src/main/ets/network/ApiClient.ets)、[clients/harmonyos/entry/src/main/ets/state/AppController.ets](../clients/harmonyos/entry/src/main/ets/state/AppController.ets)、[clients/harmonyos/entry/src/main/ets/views/ArticleReaderView.ets](../clients/harmonyos/entry/src/main/ets/views/ArticleReaderView.ets)、[clients/harmonyos/entry/src/main/ets/pages/Index.ets](../clients/harmonyos/entry/src/main/ets/pages/Index.ets) | 注册 `ohos.want.action.viewData`（`open`/`post`/`feed`/`s`），仅对已配置站点 origin 的 HTTP `/s/:code`、`/post/:id` 触发定位，支持 `POST /api/share-links` 与进度上报/恢复，浮层互斥渲染 |

## 6. 离线二维码编码器实现细节

为了避免引入外部二维码服务（泄漏内网地址或文章标题）并保持前端零新增运行时依赖，[web/src/utils/qrcode.ts](../web/src/utils/qrcode.ts) 实现了纯 TypeScript 的 ISO/IEC 18004 编码器：

- 支持 Byte 模式、纠错等级 L、版本 V1–V14（最大 458 UTF-8 字节；超限返回 `null`，由界面提示用户改用复制链接）。
- 定位图案与分离区放置后，**必须先绘制对齐图案（Alignment Pattern）再绘制时序图案（Timing Pattern）**，否则 V7–V14 位于第 6 行或第 6 列的对齐中心会被误判为已保留而跳过。
- 格式信息按 ISO/IEC 18004 Figure 25 写入（MSB 在 bit 14，LSB 在 bit 0，且保留左下暗模块 `[size-8][8]`），并按最低惩罚分从 8 种掩码中选择最佳掩码。
- 输出白底黑模块单路径 SVG（`buildQRSvgMarkup`），在浅色、深色及墨水屏模式下均固定高对比度白底黑码以保证扫码率。

## 7. 回退状态与已知边界

- **`matched_feed_only`**：当前用户已订阅该源但库内尚未拉取到目标文章，提供「打开该源」「刷新并重查」「剪藏到稍后阅读」「浏览器打开原文」。
- **`not_found`**：当前用户未订阅且库内无匹配文章，提供「一键订阅（若带有效 `feed_url`）」「剪藏到稍后阅读」「浏览器打开原文」。
- **浮层互斥**：HarmonyOS 端 `locateFallback`、`handoffPrompt` 与 `pendingShareUrl` 采用 `if / else if / else if` 互斥渲染，优先级为 `locateFallback > handoffPrompt > pendingShareUrl`，避免多张浮层重叠。
- **已知边界**：
  - 体验项 6（思源剪藏行内批注转换）按用户确认暂不纳入本次范围，`internal/siyuan/` 保持未改动。
  - 二维码容量上限为 458 UTF-8 字节；携带超长标题或摘录的链接会自动降级为提示复制链接。
  - macOS 安装包级 `feedweir://` 协议拉起与 HarmonyOS 真机 Want/UI 实拍需在打包安装环境验证，本地仅完成单元测试、编译与静态审计。
