---
name: feedweir-product-review
description: >-
  FeedWeir（讯堰）双模式产品工作流：支持「资深同类 PM（以 Inoreader 为主效率标杆）主动体检仓库并提出高价值需求池（Discovery）」以及「PM / UX / Dev / QA 四角色独立上下文对抗评审并沉淀进 OpenSpec（Review）」。适用于尚无具体点子时找方向提需求，或对新增功能、交互/UI 改版、跨端同步及高风险需求立项评审；不用于纯问答或单文件微调。
---

# FeedWeir 四角色对抗评审工作流

> 通过独立上下文、角色利益对立、两轮熔断与异步人工卡点，把单人开发最容易发生的「无反馈脑补」和「AI 礼貌一言堂」挡在写代码之前，并将最终决策沉淀进 `openspec/changes/`。

## 1. 定位、双入口路由与适用分级

### 双入口路由

| 入口 | 触发场景 | 执行链路 |
| --- | --- | --- |
| **入口 A：探索提案模式（Discovery）** | 你还没有具体需求点子，想让 AI 像做过 **Inoreader** 等同类产品的资深 PM 一样，主动体检仓库、找真实短板、提出经过团队快筛的高杠杆候选需求池 | `Stage D0 → D1 → D2`（你勾选 1 项后无缝接入 `Stage 1 → Stage 4`） |
| **入口 B：单需求评审模式（Review）** | 你已经有了明确的需求想法，需要多角色互撕、堵住交互/架构/数据漏洞并沉淀 OpenSpec | `Stage 0 → Stage 4` |

### 适用分级（评审阶段）

| 档位 | 适用场景 | 参与角色 |
| --- | --- | --- |
| **完整 4 角色模式** | 新功能、交互/UI 改版、跨端（Web / Desktop / HarmonyOS / Server）改动、触碰数据安全/鉴权/同步协议 | PM + UX + Dev + QA |
| **轻量裁剪模式（后端）** | 纯后端机制、抓取/清理/代理策略、部署配置改动（无用户界面变更） | PM + Dev + QA（省去 UX） |
| **轻量裁剪模式（局部 UI）** | 单端局部交互或视觉调整（不改 API、DB 与跨端语义） | UX + Dev/QA 互评（省去完整立项流程） |
| **不适用** | 纯问答、单文件显而易见的微调、纯文案/拼写纠错 | 直接处理，不走本工作流 |

## 2. 四条反一言堂硬纪律

1. **独立上下文隔离**：严禁在同一会话上下文里靠“角色扮演”自问自答。评审阶段必须通过 `invoke_subagent`（优先 `dsh-reviewer` 或 `research`）并行拉起独立只读子代理，或在用户启用 `/teamwork` 时分配独立队友。
2. **利益对立与否决权**：每个角色必须严格守住 [references/roles.md](./references/roles.md) 定义的职责边界、必查清单与否决红线，禁止无证据的礼貌附和。所有 `BLOCKER` 必须附带具体仓库文件路径、代码符号或规格条款作为依据。
3. **两轮熔断与异步拍板**：对抗最多 2 轮。第 2 轮仍未收敛的 `BLOCKER`，或任何会改变用户可观察行为的 `[UNCONFIRMED]` 假设，严禁 AI 擅自折中拍板，必须停机输出《异步待决策汇报单》交用户决定。
4. **单一事实源与授权边界**：最终共识统一回写 `openspec/changes/<change-id>/`（`proposal.md`、`design.md`、`specs/<capability>/spec.md`、`tasks.md`），不另建散落的多份角色文档。**完成评审与提案落盘不等于获得写代码授权**，改代码前仍须得到用户明确确认。

## 3. 标准执行流

### 前置探索阶段（仅入口 A：Discovery 模式执行）

#### Stage D0：自家产品现状体检（Product Audit）

1. 只读盘点仓库现状：
   - 根 [AGENTS.md](../../../AGENTS.md)、[docs/README.md](../../../docs/README.md)、[docs/ui-ux-design-system.md](../../../docs/ui-ux-design-system.md)、[docs/dev-rules/client-api-compatibility.md](../../../docs/dev-rules/client-api-compatibility.md)
   - `openspec/specs/` 全部已归档规格、`openspec/changes/` 在飞变更（含已完成与未完成项）
   - 必要时抽查 `internal/api/`、`web/src/` 等核心模块目录，明确区分「已实现 / 半成品 / 明显体验断点」，**严禁重复提已经做过的功能**。
2. 若需核对标杆产品的最新交互或能力边界（以 Inoreader 为主），可按需用 `search_web` 核实，不靠过期记忆编造。

#### Stage D1：资深同类 PM 主动提案

按 [references/roles.md](./references/roles.md) 的「**模式 1A：资深 PM（探索提案视角）**」拉起独立子代理（或 `/teamwork` 的 `pm` 队友），基于 Stage D0 体检事实：
1. 以 **Inoreader** 为高吞吐分诊与自动化效率主标杆，兼顾 **Reeder / Readwise Reader / Miniflux** 的克制阅读外壳与单容器自托管哲学；
2. 逐段扫描 4 条核心用户旅程（订阅发现与降噪治理 / 每日高频分诊 / 深度阅读与知识沉淀 / 自托管与跨端接续）；
3. 产出 **3–5 个具体、可执行的高杠杆候选需求**（严禁泛泛空话）；每条必须写明「Inoreader/同类标杆解法 + 行业踩坑与适配 FeedWeir 的裁剪点 + 预估 ROI」。

#### Stage D2：团队快筛毒打（Human Gate 0）

1. 按 [references/roles.md](./references/roles.md) 中各角色的「Discovery 快筛视角」，**同时并行**拉起 **UX、Dev、QA** 三个独立只读子代理，对这 3–5 个候选需求执行盲审快筛（彼此不可见对方意见）。
2. 每个子代理对每项需求仅给三态判定（`RECOMMEND` / `TRIM` / `DROP`）+ 一句话核心风险/成本/反模式依据，不展开冗长详设。
3. 使用 [references/templates.md](./references/templates.md) 的**模板 0《资深 PM 提案与团队快筛表》**汇总交付用户勾选（Human Gate 0）。
4. **衔接评审**：用户选定某 1 项需求（例如「选 P2 进详审」或「P1 裁剪后进详审」）后，直接进入下方 `Stage 1 → Stage 4` 完成详设、2 轮深度对抗与 OpenSpec 沉淀。**未获用户勾选前，不落盘 OpenSpec，不改代码。**

---

### 正式评审阶段（入口 B 直接从此开始；入口 A 勾选需求后从 Stage 1 接入）

### Stage 0：盘点与澄清（Human Gate 1）

1. 先只读核对项目现行基线：
   - 根 [AGENTS.md](../../../AGENTS.md) 与 [docs/README.md](../../../docs/README.md)
   - [docs/ui-ux-design-system.md](../../../docs/ui-ux-design-system.md)（涉及 UI / 交互 / 术语时必读）
   - [docs/dev-rules/client-api-compatibility.md](../../../docs/dev-rules/client-api-compatibility.md)（涉及 API / 鉴权 / 同步 / 媒体时必读）
   - `openspec/specs/` 对应能力规格与 `openspec/changes/` 中同主题在飞变更
   - 触碰桌面端或鸿蒙端时加读 `clients/desktop/AGENTS.md` / `clients/harmonyos/AGENTS.md`
2. 识别影响目标、边界、术语、数据保护语义或跨端范围的关键模糊点。
3. 若存在未决问题，使用 [references/templates.md](./references/templates.md) 的**模板 1《需求澄清与假设冻结单》**一次性抛出 5–8 个关键选择题（也可建议用户先运行 `/grill-me` 厘清需求）。
4. 若用户明确表示“先出方案我晚点看”，所有未获确认的前提必须显式标注 `[UNCONFIRMED]`，不得伪装成既定共识，统一留到 Stage 3 集中交用户拍板。

### Stage 1：起草方案（PM + UX）

基于仓库真实代码与既有规范产出单一方案草案，至少覆盖：
- **Why**：真实痛点、频次与验收目标；
- **Non-Goals**：本轮明确不做的事项（控制范围）；
- **核心交互与状态矩阵**：入口、路径、空态/加载态/错误态/禁用态、多端差异（仅涉及 UI 时）；
- **数据与跨端影响面**：DB / API / 同步 / 鉴权 / 媒体 / 术语影响；
- **待确认假设清单**：保留所有 `[UNCONFIRMED]` 标记。

### Stage 2：Round 1 并行盲审（Dev & QA 独立挑刺）

1. 按 [references/roles.md](./references/roles.md) 的 Prompt 骨架，**同时并行**拉起独立只读子代理执行盲审（默认拉起 `Dev` 与 `QA`；若草案主要由 PM 或纯技术视角起草，同步拉起 `UX` 盲审）。
2. **禁止互相透题**：Round 1 各子代理彼此不可见对方的评审意见，避免从众偏见。
3. 每个子代理必须使用 [references/templates.md](./references/templates.md) 的**模板 2《独立角色评审意见卡》**输出：首行三态结论（`APPROVE` / `REJECT_WITH_BLOCKERS` / `PASS_WITH_RISK`），以及带依据与替代方案的 `BLOCKER` / `RISK` / `SUGGESTION` 列表。

### Stage 3：Round 2 收敛与熔断（Human Gate 2）

1. 起草侧（PM + UX）必须逐条回应所有 `BLOCKER`：要么采纳并修订草案，要么给出证据充分的反驳理由与代价说明（不得静默忽略或口头承诺“后续注意”）。
2. 将修订稿与回应摘要发回对应评审子代理做第 2 轮终审：第 2 轮**只判 `RESOLVED` / `UNRESOLVED`**，禁止发散引入全新需求。
3. **触发熔断**：若第 2 轮结束后仍有 `UNRESOLVED` 的 `BLOCKER`，或草案仍存在改变用户可观察行为的 `[UNCONFIRMED]` 假设，立即停止自动推进。
4. 使用 [references/templates.md](./references/templates.md) 的**模板 3《异步待决策汇报单》**向用户交付：
   - 团队已自动拦截并修正的问题；
   - 仍未收敛或待拍板的 1–3 个分歧选项对比（含支持角色、代价、适用条件）；
   - 拍板后拟写入 OpenSpec 的变更目录与工件预览。

### Stage 4：沉淀 OpenSpec

待用户拍板后：
1. 若 `openspec/changes/` 中已存在同主题变更，则在原变更上**增量修订**（保留既有历史记录，被取代的旧决策标 `SUPERSEDED`）；否则新建 `openspec/changes/<change-id>/`。
2. 写入或更新 `proposal.md`、`specs/<capability>/spec.md`、`tasks.md`；凡存在真实技术取舍或被否决方案，必须使用 [references/templates.md](./references/templates.md) 的**模板 4《对抗评审决策与否决记录》**写入 `design.md`，防止后续会话重踩旧坑。
3. 提醒用户：若本机已安装 `openspec` CLI，可执行 `openspec validate` 校验格式；并明确说明「提案已落盘，尚未改代码，确认实施范围后再进入开发」。

## 4. 两种运行方式

- **默认模式（单会话多子代理）**：用户触发 `/feedweir-product-review` 或点名使用本工作流。主 Agent 作为协调者跑通 Stage 0 → 4，在 Stage 2 / 3 用 `invoke_subagent`（`dsh-reviewer` 或 `research`）并行调用独立只读子代理完成盲审与终审。
- **群聊协作模式（`/teamwork`）**：跨多端重大改版或深度重构时，用户先开启 `/teamwork`，协调者按 [references/roles.md](./references/roles.md) 拉起 `pm`、`ux`、`dev`、`qa` 四个独立上下文队友在共享消息板按本协议推进，并严格执行 2 轮熔断与异步汇报。

## 5. 产物检查清单

交付前自检：
- **Discovery 模式（入口 A）**：已完成仓库体检并显式排除已实现/进行中能力；每条候选需求均包含 Inoreader/同类实战对照、反模式避坑与适配 FeedWeir 的裁剪点；已经过 UX / Dev / QA 三角色独立快筛；未越权跳过 Human Gate 0 直接写 OpenSpec 或改代码；
- **Review 模式（入口 B）**：所有 `BLOCKER` 均有具体仓库文件/符号/规格依据，无空泛措辞；
- 未出现无行号约束违例（文档与回复内不使用 `#L` 锚点或 `路径:行号`）；
- 产品文案严格符合 `docs/ui-ux-design-system.md` 术语（`低噪订阅` / `低噪折叠` / `稍后阅读` / `永久珍藏`）；
- 未越权修改运行时代码或未经确认就宣称“已拍板”。
