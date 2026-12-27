# 讯堰（FeedWeir）

> **FeedWeir** = **Feed（信息流）+ Weir（堰，拦蓄水流的小坝）**  
> 寓意：把奔涌的互联网信息流「蓄」在自己的小堰里，数据完全掌握在自己手中，从容阅读。

**讯堰（FeedWeir）** 是一款专为 **NAS / 家用服务器** 打造的极简、轻量、单容器自托管 RSS 阅读器。它提供高效的三栏阅读与键盘流体验，同时把**数据安全与零平台锁定**放在第一位——你不再需要担心任何商业云端服务哪天突然停运、封号或清空你的收藏与订阅。

---

## 核心特性

### 四层数据安全保障（支持 SSD + 机械硬盘冷热分离）
1. **精准保护边界 + 180 天可控自动清理**：只有显式加入「稍后阅读」、打上标签 / 批注或设为「永久珍藏」（免自动清理 · 本地存图）的文章才会**永久保留**（即使退订源也保留）；其余普通文章（含「低噪订阅」与「低噪折叠」文章）默认按 **180 天**自动清理（管理员可在设置中改为 `0` 不清理，或自定义 `3~3650` 天，防止长期积压占满硬盘）。
2. **全文章图片自动转本地内链 + 清理同步回收**：默认开启全站图片自动本地化（`archive_all_media = true`），新入库与抓全文后的文章会自动将 `<img>`、`srcset`、`<picture>`、`video[poster]` 与缩略图下载保存为 `/api/media/asset/...` 站内内链，防止源站删图导致裂图；当过期文章被自动清理或退订时，**不再被任何保留文章引用的图片文件也会同步回收删除**。
3. **SQLite NAS 调优与每日热备份轮转**：开启 WAL 读写双池（默认 `FEEDWEIR_SQLITE_READ_CONNS=4`）+ 8MB 默认页缓存预算拆分（`cache_size`，使用内建 `pcache1` 保障并发安全；`modernc.org/memory` 存在约 ~2× 页槽圆整开销，`512m` 容器建议保持保守配置）+ `temp_store=DEFAULT` + 增量空间回收（`auto_vacuum=INCREMENTAL`），按日集中调度清理与 `VACUUM INTO` 热备份，减少对机械硬盘的唤醒。
4. **开放标准零锁定全量导出**：
   - 标准 **OPML 2.0** 导入 / 导出（保留文件夹结构，导入支持 4 态预览：新增 / 已存在 / 低噪恢复 / 冲突提醒，可与其他主流 RSS 阅读器双向迁移）。
   - **一键下载全量便携归档 `.zip`**：内含 `subscriptions.opml`、`metadata.json` 及全部受保护文章的**独立 Markdown 文件（含 YAML Frontmatter）** 与对应本地图片，可直接放入 Obsidian / 思源笔记长期保存。

### 高效率阅读体验
- **三栏响应式 PWA + 32 套主题与独立纸面配色**：支持跟随系统 / 浅色 / 深色共 32 套主题、电子墨水屏模式、以及**独立阅读纸面配色**（如「深壳暖纸」组合）；文章标题回归正文自然滚动流配吸顶渐显单行标题，提供预计阅读时长与字数、`Aa` 快捷排版与纸面切换、代码块 `highlight.js` 高亮、点击图片灯箱缩放、顶栏 0–3 个自定义固定槽、文末收尾栏与下一篇预览卡、全局不中断播客条、0 订阅源 3 步冷启动向导。
- **3 种差异化列表视图 + 零跳转分诊**：锁定 **紧凑标题 / 杂志 / 卡片网格** 3 种视图（兼容旧版 `columns` 自动映射为 `grid`），区分**全局 vs 单订阅源**以及**桌面端 vs 移动端**独立生效；支持桌面端 Hover 悬浮快操作胶囊、拖拽整理订阅源分组、滚底自动加载与「全部标已读并进入下一个未读源」收口卡；提供「今日 / 全部 / 特别关注 / 稍后阅读 / 划线与笔记 / 最近阅读」聚合视图。
- **全能命令面板与移动手势**：`Cmd/Ctrl + K` 命令面板同时支持全库文章/批注关键词与语义搜索、订阅源/文件夹/标签模糊直达、以及 `>` 前缀快捷动作；移动端 PWA 提供离线外壳 Service Worker 与 PNG/iOS 图标、列表左/右滑动切已读与稍后读、阅读区左缘右滑返回以及底部安全区拇指工具栏。
- **全套单键快捷键**：`?` 快捷键面板、`Cmd/Ctrl + K` 命令面板、`J/K/H/L` 移动、`N/P` 切篇、`Space / Shift+Space` 翻页（到底自动下一篇）、`O/Enter` 打开、`M / Shift+M` 标记已读、`,` 切换未读、`Y` 稍后阅读、`E` 折叠/恢复文章、`F` 切换永久珍藏、`I` 加载网页全文、`T` 语音朗读、`V / Shift+V` 打开原文、`R` 刷新、`B` 仅看未读、`A` 添加订阅、`=/-` 调字号、`U` 全屏、`Shift+C` 复制链接。

### 知识沉淀、自动化与多用户能力
- **入库与低噪折叠规则引擎**：支持按订阅源或全局配置关键词/正则自动低噪折叠、自动打标、自动加入稍后阅读与 Webhook 推送。
- **网页剪藏、划线边注与文章双链**：支持浏览器剪藏扩展 / 弹窗一键保存任意网页到稍后阅读，支持多色划线、追记评论、宽屏边注栏与文章间双链引用。
- **向量语义搜索、思源笔记同步与 MCP 接口**：可选接入 Embedding 实现自然语言语义搜索，一键增量推送文章与图片至思源笔记，提供可选读写权限的 MCP 接口供外部 AI 助手调用。
- **订阅源健康度体检与网络恢复补图**：集中查看连续失败 / 长期未更新的异常订阅源，支持网络恢复后一键补抓失败文章与历史裂图。
- **多用户 RBAC 安全鉴权**：首次访问初始化首个管理员账号（无公开注册），管理员可在后台创建/禁用/重置/删除普通用户（`admin` / `user`），各用户订阅、文章、离线缓存与个人设置严格隔离，支持全局或单源 HTTP/SOCKS5 代理拉取海外源。

---

## Docker Compose 部署

任意支持 Docker Compose 的 x86_64 / arm64 主机（NAS、家用服务器、VPS）均可部署。

### 第 1 步：准备目录与冷热分离路径（SSD + 机械硬盘）
1. 推荐采用 **SSD 存容器与主库 + HDD 存冷数据父目录**：
   - SSD（如 `/volume1/docker/feedweir/data` → 容器 `/data`）：存放高频读写的 `feedweir.db`、WAL 与 `logs/`（响应快，且不唤醒机械盘）
   - 机械硬盘（如 `/volume2/docker_data/feedweir` → 容器 `/storage`）：只需挂载一个父目录，启动时自动识别并在其下创建 `assets/`、`backups/`、`exports/` 及后续新增保存类子目录
   （如只想单盘集中存放，保留默认 `./data` 即可。）
2. 复制并按需编辑 `.env`：
   ```bash
   cp .env.example .env
   ```
   在 `.env` 中填入对应路径（也可顺带配置 `FEEDWEIR_PORT`、`FEEDWEIR_PROXY_URL`、`FEEDWEIR_SQLITE_CACHE_MB=8` 等）。

### 第 2 步：启动容器
1. 在包含本仓库 `docker-compose.yml` 与 `.env` 的目录执行：
   ```bash
   docker compose up -d
   ```
   （也可在 NAS 系统自带的 Docker / 容器管理界面中，以该目录创建 Compose 项目。）
   - Compose 默认拉取多架构预构建镜像 `ghcr.io/jokeenzhang/feedweir:latest`（`amd64 + arm64`）；如需从本地源码构建，取消 `docker-compose.yml` 中 `build: .` 注释并将 `image` 改为 `feedweir:latest`。
   - Compose 默认挂载 `/data` 单目录，取消 `/storage` 卷注释即可启用免目录环境变量的冷热分离；同时内置 512MB 内存上限、日志轮转（防写爆 SSD）以及 `SQLite` 调优环境变量。
   > **升级兼容提示**：
   > - 若你从旧版 4 卷配置（`/data`、`/assets`、`/backups`、`/exports`）切换到新 2 卷 `/storage` 方案，**必须同步删掉**旧的 `:/assets`、`:/backups`、`:/exports` 卷映射 **以及** `FEEDWEIR_ASSETS_DIR`、`FEEDWEIR_BACKUPS_DIR`、`FEEDWEIR_EXPORTS_DIR` 环境变量；否则旧环境变量优先级高于 `/storage`，会在容器临时层新建空目录并导致旧图与热备失联。
   > - 若现有 `.env` 仍保留 3 个独立 HDD 目录变量（`FEEDWEIR_HOST_ASSETS_DIR` / `BACKUPS_DIR` / `EXPORTS_DIR`），请改用 `docker compose -f docker-compose.yml -f docker-compose.legacy-mounts.yml up -d`。
   > **提示**：如果你通过反向代理开启了 HTTPS（如 `https://rss.yourdomain.com`），请将 `FEEDWEIR_SECURE_COOKIE` 设为 `true`；若要订阅同台主机上的内网 RSSHub，请将 `FEEDWEIR_ALLOW_PRIVATE_FEEDS` 设为 `true`；当 `/data` 在本地直连 SSD 时，可在 `.env` 将 `FEEDWEIR_SQLITE_MMAP_MB` 设为 `256` 进一步提速。
2. 浏览器访问 `http://<主机IP>:8080` 即可进入首次初始化向导设置密码。

### 第 3 步：从其他阅读器 OPML 迁移
1. 在原 RSS 阅读器（FreshRSS、Inoreader、Feedly 等）中导出订阅源，得到 `.opml` 文件。
2. 登录讯堰（FeedWeir）→ 点击左侧「订阅源」旁菜单 → **导入 OPML**，选择该 `.opml` 文件，即可完整还原你的文件夹层级与全部订阅源。

### 第 4 步：3-2-1 数据备份建议（推荐）
- 讯堰每天会自动把 SQLite 热备份写入你所配置的 `backups` 目录（默认 `./data/backups/` 或分离后的机械硬盘备份目录）。
- 使用 NAS 的同步备份功能（或 rsync / rclone 等工具），将 `backups` 与 `assets` 目录定期单向备份到云盘（OneDrive / WebDAV 等）或外接移动硬盘，即可实现**本地 RAID + 本地热备 + 异地备份**三重保险。

### 第 5 步：WebDAV 云备份瘦身与跨容器双轨恢复
在「设置 → 数据安全中心 → WebDAV 个人云备份与恢复」中支持三种模式：
1. **轻量快照（`profile`，`.json`）**：仅包含个人阅读/主题设置、OPML 订阅结构、文件夹、标签与划线笔记文本，体积最小。
2. **全量便携归档（`full`，`.zip`）**：包含上述全部内容 + 历史文章正文、评论时间线与可迁移文章数据；**图片打包策略**默认只打包**受保护文章图片**（`protected`：稍后阅读 / 标签 / 笔记 / 永久珍藏），也可按需切换为 `none`（不打包图片）或 `all`（全部缓存图片）。在新容器从该 `.zip` 恢复时，会无损合并个人配置、订阅偏好、历史文章、全文索引、标签、划线评论时间线与归档图片。
3. **整库 SQLite 快照（`db`，仅管理员，`.zip`）**：通过 `VACUUM INTO` 打包全实例 `feedweir.db` 进行灾备；恢复时会先校验 SQLite 文件头、`PRAGMA integrity_check` 与核心表结构并暂存为 `feedweir.db.pending-restore`，下次重启容器时自动提前备份原库并原子切换生效。

### 第 6 步：内置 Clash（Mihomo）规则分流与海外 RSS 订阅代理
1. **单容器内置 Clash（推荐，免 YAML / 免双容器）**：Docker 主镜像已内置 Mihomo 内核与中国大陆（CN）`.mrs` 分流规则集；管理员登录管理后台 **设置 → 抓取与代理**，粘贴 Clash 订阅链接并开启开关，即可直接使用**规则模式（国内直连、海外代理）**、**全局代理 / 全局直连热切换**、**自定义域名/网段规则**、节点延迟测速与故障转移。
2. **已有局域网代理（如 Clash Verge）**：无需开启内置 Clash，直接在管理后台「抓取与代理」填写混合端口（如 `http://192.168.1.2:7890` 或 `socks5://192.168.1.2:7891`），并可点击「测试代理连通性」实时诊断延迟与状态码。
3. **可选独立 Mihomo Sidecar**：如偏好把代理内核拆出主容器运行，仍可使用伴生编排：
   - 将 `deploy/mihomo/config.yaml.example` 复制为 `./mihomo/config.yaml` 并填入订阅地址与 `secret`；
   - 执行：
     ```bash
     docker compose -f docker-compose.yml -f docker-compose.mihomo.yml up -d
     ```
   - 编排会自动为 `feedweir` 注入 `FEEDWEIR_PROXY_URL=http://mihomo:7890`（若开启内置 Clash 或后台 `proxy_url`，以高优先级生效）。

---

## 环境变量配置说明

可直接写入 `.env`（供 `docker compose up -d` 读取）或在直接运行二进制 / `docker run -e` 时注入；除特别注明外，Compose 默认已针对 `512m` 内存 NAS 容器预设保守默认值。

### 内存与 SQLite 调优

| 变量 | 默认值 | 可选范围 | 说明 |
|---|---|---|---|
| `FEEDWEIR_SQLITE_CACHE_MB` | `8` | `2`–`2048`（MB） | SQLite 总页缓存预算（WAL 双池对半切分）；内建 `pcache1` 配合 `modernc.org/memory` 约有 ~2× 页槽圆整开销，`512m` 限额建议保持 `8`–`32` |
| `FEEDWEIR_SQLITE_READ_CONNS` | `4` | `0`–`16` | SQLite WAL 只读连接池并发数；设为 `0` 可关闭读池并秒级回退单连接模式 |
| `FEEDWEIR_SQLITE_MMAP_MB` | `0` | `0`–`4096`（MB） | SQLite `mmap_size`；仅当 `/data` 位于本地直连盘时建议设为 `256`，NFS/SMB 挂载请保持 `0` |
| `FEEDWEIR_THUMB_CACHE_MB` | `4` | `0`–`64`（MB） | 服务端缩略图内存 LRU 缓存上限；设为 `0` 可完全关闭缓存（客户端仍有长期缓存） |
| `FEEDWEIR_GOMEMLIMIT` / `GOMEMLIMIT` | `128MiB` | Go 内存格式 | 主进程软内存上限（配合内置 Mihomo 默认 `48MiB` 软上限，适配 NAS 低内存部署） |
| `FEEDWEIR_GOGC` / `GOGC` | `40` | 正整数或 `off` | Go GC 触发阈值（Compose 用 `FEEDWEIR_GOGC` 注入到 `GOGC`），降低长期运行的常驻堆占用 |
| `FEEDWEIR_MIHOMO_GOMEMLIMIT` | `48MiB` | Go 内存格式 | 内置 Mihomo 子进程软内存上限 |
| `FEEDWEIR_MIHOMO_GOGC` | `25` | 正整数或 `off` | 内置 Mihomo 子进程 GC 触发阈值 |

### 网络、外挂渲染与安全

| 变量 | 默认值 | 说明 |
|---|---|---|
| `FEEDWEIR_PROXY_URL` | 空 | 全局 HTTP / SOCKS5 代理地址（如 `http://192.168.1.2:7890` 或 `socks5://127.0.0.1:1080`） |
| `FEEDWEIR_RENDERER_URL` | 空 | 可选外挂 JS 渲染服务地址（兼容 Firecrawl `/v1/scrape`），普通 HTTP 抓取正文失败时自动回退 |
| `FEEDWEIR_RENDERER_TOKEN` | 空 | 外挂 JS 渲染服务认证 Token |
| `FEEDWEIR_CORS_ORIGINS` | 空 | 允许跨域访问的 Origin 白名单，逗号分隔（如 `tauri://localhost`，自动忽略 `*` 与 `null`） |
| `FEEDWEIR_TRUSTED_PROXIES` | 空 | 受信任反向代理 IP/CIDR 白名单，逗号分隔（如 `127.0.0.1,172.16.0.0/12`）；仅当直连来源命中白名单时才解析 `X-Forwarded-For` / `X-Real-IP` 用于登录限流与脱敏日志 |
| `FEEDWEIR_SECURE_COOKIE` | `false` | 经 HTTPS 反向代理访问时设为 `true` |
| `FEEDWEIR_ALLOW_PRIVATE_FEEDS` | `false` | 允许抓取内网 / 回环地址订阅源（如部署在同一台 NAS 上的 RSSHub）时设为 `true` |
| `FEEDWEIR_LOG_LEVEL` | `info` | 日志级别（`debug` / `info` / `warn` / `error`）；支持在管理员设置页运行时热切换（`debug` 默认 30 分钟自动回退） |
| `FEEDWEIR_LOG_FORMAT` | `text` | 日志格式（`text` / `json`） |
| `FEEDWEIR_LOGS_DIR` | `<DATA_DIR>/logs`（Compose `/data/logs`） | 服务端滚动日志文件目录（`feedweir.log`） |
| `FEEDWEIR_LOG_MAX_SIZE_MB` | `10` | 单份日志滚动阈值（MB，范围 `0`–`100`；设为 `0` 仅写 `stderr`） |
| `FEEDWEIR_LOG_MAX_FILES` | `5` | 滚动保留的历史备份份数（范围 `1`–`20`） |

### 服务端目录与 Docker Compose 编排

| 变量 | 默认值 | 说明 |
|---|---|---|
| `FEEDWEIR_IMAGE` | `ghcr.io/jokeenzhang/feedweir:latest` | Docker Compose 使用的预构建镜像地址（本地源码构建时改为 `feedweir:latest` 并启用 `build: .`） |
| `FEEDWEIR_PORT` | `8080` | Compose 宿主机对外映射端口 |
| `FEEDWEIR_ADDR` | `:8080` | 服务端 HTTP 监听地址（非 Compose 直启二进制时常用） |
| `FEEDWEIR_DATA_DIR` | `./data`（容器内 `/data`） | 热数据父目录（SQLite 主库 `feedweir.db` + WAL，默认含 `logs/`） |
| `FEEDWEIR_STORAGE_DIR` | 自动识别 | 可选冷数据父目录（托管 `assets/`、`backups/`、`exports/` 及未来保存类子目录）。容器默认 `/data` 模式下，若挂载了 `/storage` 卷则**无需设置本变量即可自动启用**；否则回落到 `FEEDWEIR_DATA_DIR` |
| `FEEDWEIR_ASSETS_DIR` | `<STORAGE_DIR>/assets` | 可选细粒度覆盖：离线图片归档目录（兼容旧配置） |
| `FEEDWEIR_BACKUPS_DIR` | `<STORAGE_DIR>/backups` | 可选细粒度覆盖：每日 SQLite 热备份目录（兼容旧配置） |
| `FEEDWEIR_EXPORTS_DIR` | `<STORAGE_DIR>/exports` | 可选细粒度覆盖：导出归档临时/输出目录（兼容旧配置） |
| `FEEDWEIR_HOST_DATA_DIR` | `./data` | 宿主机映射至容器 `/data` 的路径（建议放 SSD） |
| `FEEDWEIR_HOST_STORAGE_DIR` | `./storage` | 可选冷热分离：取消 `docker-compose.yml` 中 `/storage` 卷注释后映射至容器 `/storage`（建议放 HDD） |
| `TZ` | `Asia/Shanghai` | 容器时区（在 `docker-compose.yml` 中设置） |
| `PUID` / `PGID` | `1000` / `1000` | 容器文件属主 UID/GID（取消 `docker-compose.yml` 中 `user:` 行注释后生效） |

---

## 日志查看与问题反馈导出

容器默认以 `FEEDWEIR_LOG_LEVEL=info` 输出结构化运行日志到标准错误流（由 Docker `json-file` 轮转管理，最大 `10m × 3` 份），同时滚动落盘至 `/data/logs/feedweir.log`（默认 `10MB × 5` 份），并自动过滤健康检查与静态资源噪音、对密码 / Cookie / Token / 用户名 / URL 路径与查询参数及客户端 IP 末段进行脱敏。

**方式一（推荐，无需 SSH）：** 管理员登录 Web 设置页 →「数据与安全」→「运行日志与问题诊断」，可直接切换运行时日志级别（切至 `debug` 默认 30 分钟自动回退）、预览最近日志、下载服务端日志或一键导出完整脱敏诊断包 `.zip`。

**方式二（命令行导出）：**

```bash
# 导出最近 500 行容器日志
docker logs --tail 500 feedweir > feedweir.log

# 或通过 Docker Compose 导出最近 24 小时日志
docker compose logs --since 24h feedweir > feedweir.log
```

若需要定位偶发网络或静态资源加载问题，可在网页设置页临时切至 `debug`（或在 `.env` 中设置 `FEEDWEIR_LOG_LEVEL=debug` 并重启容器）复现后导出日志，排障完成后再改回 `info`。

---

## 本地开发与交叉编译

```bash
# 1. 运行后端与全部单元/集成测试
make test

# 2. 构建前端 PWA 并嵌入后端（产物自动输出至 internal/webui/dist）
make build-web

# 3. 编译本机可执行程序并运行
make build && ./feedweir

# 4. 在 macOS 等开发机交叉编译 Linux x86_64 单二进制
make build-linux
```
