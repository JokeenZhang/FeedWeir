# 讯堰（FeedWeir）

> **FeedWeir** = **Feed（信息流）+ Weir（堰，拦蓄水流的小坝）**  
> 寓意：把奔涌的互联网信息流「蓄」在自己的小堰里，数据完全掌握在自己手中，从容阅读。

**讯堰（FeedWeir）** 是一款专为 **NAS / 家用服务器** 打造的极简、轻量、单容器自托管 RSS 阅读器。它提供高效的三栏阅读与键盘流体验，同时把**数据安全与零平台锁定**放在第一位——你不再需要担心任何商业云端服务哪天突然停运、封号或清空你的收藏与订阅。

---

## 核心特性

### 四层数据安全保障（支持 SSD + 机械硬盘冷热分离）
1. **精准保护边界 + 180 天可控自动清理**：只有显式加入「稍后阅读」、打上标签或点击「永久离线归档」的文章才会**永久保留**（即使退订源也保留）；其余普通已读与普通未读文章默认按 **180 天**自动清理（管理员可在设置中改为 `0` 不清理，或自定义 `3~3650` 天，防止长期积压占满硬盘）。
2. **全文章图片自动转本地内链 + 清理同步回收**：默认开启全站图片自动本地化（`archive_all_media = true`），新入库与抓全文后的文章会自动将 `<img>`、`srcset`、`<picture>`、`video[poster]` 与缩略图下载保存为 `/api/media/asset/...` 站内内链，防止源站删图导致裂图；当过期文章被自动清理或退订时，**不再被任何保留文章引用的图片文件也会同步回收删除**。
3. **SQLite NAS 调优与每日热备份轮转**：开启 WAL + 64MB 内存页缓存（`cache_size`）+ 内存临时表（`temp_store=MEMORY`）+ 增量空间回收（`auto_vacuum=INCREMENTAL`），按日集中调度清理与 `VACUUM INTO` 热备份，减少对机械硬盘的唤醒。
4. **开放标准零锁定全量导出**：
   - 标准 **OPML 2.0** 导入 / 导出（保留文件夹结构，可与其他主流 RSS 阅读器双向迁移）。
   - **一键下载全量便携归档 `.zip`**：内含 `subscriptions.opml`、`metadata.json` 及全部受保护文章的**独立 Markdown 文件（含 YAML Frontmatter）** 与对应本地图片，可直接放入 Obsidian / 思源笔记长期保存。

### 高效率阅读体验
- **三栏响应式 PWA + 完整体验细节**：支持纸质（Sepia）/ 浅色 / 深色 / 自动四态主题、`Aa` 快捷排版（字体 / 字号 / 行高 / 版心宽度）、代码块 `highlight.js` 高亮、点击图片灯箱缩放、全局不中断播客条、订阅源置顶与自定义起始页。
- **4 种列表视图 + 单源/双端独立配置**：支持 **列表 / 杂志 / 多列 / 网格** 4 种视图、摘要行数、缩略图、从旧到新排序、滚动标已读；支持区分**全局 vs 单订阅源**以及**桌面端 vs 移动端**独立生效。
- **全套单键快捷键**：`?` 快捷键面板、`J/K/H/L` 移动、`N/P` 切篇、`O/Enter` 打开、`M / Shift+M` 标记已读、`,` 切换未读、`Y` 稍后阅读、`I` 加载网页全文、`T` 语音朗读、`V / Shift+V` 打开原文、`R` 刷新、`B` 仅看未读、`A` 添加订阅、`=/-` 调字号、`U` 全屏、`Shift+C` 复制链接。
- **多用户 RBAC 安全鉴权**：首次访问初始化首个管理员账号（无公开注册），管理员可在后台创建/禁用/重置/删除普通用户（`admin` / `user`），各用户订阅、文章与个人设置严格隔离，支持全局或单源 HTTP/SOCKS5 代理拉取海外源。

---

## Docker Compose 部署

任意支持 Docker Compose 的 x86_64 / arm64 主机（NAS、家用服务器、VPS）均可部署。

### 第 1 步：准备目录与冷热分离路径（SSD + 机械硬盘）
1. 推荐采用 **SSD 存容器与主库 + HDD 存图片与备份**：
   - SSD（如 `/volume1/docker/feedweir/data`）：存放高频读写的 `feedweir.db`（响应极快，且不唤醒机械盘）
   - 机械硬盘（如 `/volume2/Media/feedweir-assets` 与 `/volume2/Backup/feedweir-backups`）：存放大体积离线图片与每日热备份快照
   （如只想单盘集中存放，保留默认 `./data` 即可。）
2. 复制并按需编辑 `.env`：
   ```bash
   cp .env.example .env
   ```
   在 `.env` 中填入对应路径（也可顺带配置 `FEEDWEIR_PORT`、`FEEDWEIR_PROXY_URL`、`FEEDWEIR_SQLITE_CACHE_MB=64` 等）。

### 第 2 步：启动容器
1. 在包含本仓库 `docker-compose.yml` 与 `.env` 的目录执行：
   ```bash
   docker compose up -d
   ```
   （也可在 NAS 系统自带的 Docker / 容器管理界面中，以该目录创建 Compose 项目。）
   - Compose 已内置 4 个独立卷映射（`/data`、`/assets`、`/backups`、`/exports`）、512MB 内存上限、日志轮转（防写爆 SSD）以及 `SQLite` 调优环境变量。
   > **提示**：如果你通过反向代理开启了 HTTPS（如 `https://rss.yourdomain.com`），请将 `FEEDWEIR_SECURE_COOKIE` 设为 `true`；若要订阅同台主机上的内网 RSSHub，请将 `FEEDWEIR_ALLOW_PRIVATE_FEEDS` 设为 `true`；当 `/data` 在本地直连 SSD 时，可在 `.env` 将 `FEEDWEIR_SQLITE_MMAP_MB` 设为 `256` 进一步提速。
2. 浏览器访问 `http://<主机IP>:8080` 即可进入首次初始化向导设置密码。

### 第 3 步：从其他阅读器 OPML 迁移
1. 在原 RSS 阅读器（FreshRSS、Inoreader、Feedly 等）中导出订阅源，得到 `.opml` 文件。
2. 登录讯堰（FeedWeir）→ 点击左侧「订阅源」旁菜单 → **导入 OPML**，选择该 `.opml` 文件，即可完整还原你的文件夹层级与全部订阅源。

### 第 4 步：3-2-1 数据备份建议（推荐）
- 讯堰每天会自动把 SQLite 热备份写入你所配置的 `backups` 目录（默认 `./data/backups/` 或分离后的机械硬盘备份目录）。
- 使用 NAS 的同步备份功能（或 rsync / rclone 等工具），将 `backups` 与 `assets` 目录定期单向备份到云盘（OneDrive / WebDAV 等）或外接移动硬盘，即可实现**本地 RAID + 本地热备 + 异地备份**三重保险。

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
