# 文档总索引

> **状态说明**：`authoritative` = 现行有效，修改对应代码前必读；`参考` = 产品说明、背景资料或历史记录。
> 功能行为规格正本在 OpenSpec，本索引不重复维护需求正文。

## 一、工程契约与产品入口

| 文档 / 目录 | 类型 | 状态 | 管辖代码 / 说明 |
| --- | --- | --- | --- |
| [dev-rules/client-api-compatibility.md](dev-rules/client-api-compatibility.md) | 跨端契约 | authoritative | `internal/api/`、`internal/auth/`、`internal/media/` 与各客户端鉴权/同步边界 |
| [ui-ux-design-system.md](ui-ux-design-system.md) | UI/交互设计规范 | authoritative | 修改 `web/src/` UI 布局、文案术语、主题样式与交互前必读 |
| [handoff-and-share-design.md](handoff-and-share-design.md) | 设计与实现 | 参考 | 跨端接续（Handoff / Deep Link）与规范链接匹配/站内分享的四端协议与实现说明 |
| [../AGENTS.md](../AGENTS.md) | 根入口 | authoritative | 四端边界、硬红线与服务端构建测试命令 |
| [../clients/desktop/AGENTS.md](../clients/desktop/AGENTS.md) | 子入口 | authoritative | Tauri v2 桌面端边界与本地命令 |
| [../clients/harmonyos/AGENTS.md](../clients/harmonyos/AGENTS.md) | 子入口 | authoritative | HarmonyOS 原生端边界与媒体鉴权约定 |
| [../README.md](../README.md) | 产品与部署 | 参考 | 产品特性、Docker Compose 冷热分离部署与 OPML 迁移指引 |
| [../.agents/skills/feedweir-product-review/SKILL.md](../.agents/skills/feedweir-product-review/SKILL.md) | 研发评审工作流 | 参考 | 资深同类 PM 探索提案（对标 Inoreader 等标杆）+ PM / UX / Dev / QA 四角色对抗评审与 OpenSpec 沉淀协议（`/feedweir-product-review`） |

## 二、OpenSpec 规格与变更

| 路径 | 类型 | 状态 | 管辖范围 |
| --- | --- | --- | --- |
| [../openspec/specs/](../openspec/specs/) | 行为规格正本 | authoritative | 已归档规格：`auth-and-deployment`、`data-safety`、`feed-ingestion`、`reader-ui` |
| [../openspec/changes/](../openspec/changes/) | 在飞变更 | 参考 | 进行中提案：`client-foundation-api`、`desktop-tauri-client`、`harmonyos-native-client`、`network-recovery-and-diagnostics-logging`、`ui-ux-redesign-and-customization`、`mark-read-older-and-undo` |
