# BookWeave 设计文档

> 独立的**小说 → 风月平台 AI 对话游戏包**自动化生产工具。Go 后端 + Vue 前端 + SQLite + BYOK LLM（OpenAI 兼容接口）。
> 输入整本小说，工具自行分块、逐段分析、增量提取事实并持续更新 Markdown 档案；随后按生成器规则**产出核心提示词 + 世界书词条 + 引导页 HTML**，最终**组装成风月平台可导入的游戏包 JSON**。
> 三个关键词：**全程自动化**（一键从小说到成品）、**用户可控**（每一步可干预/配置）、**可查看进度**（实时阶段/块/产物进度）。
> 本设计**不依赖、不复用** `E:\AILISI` 下的爬虫项目及其数据。
>
> 基准材料（已存档）：
> - `docs/samples/game-package-sample.json` — 风月平台导出 JSON 样例（40 个顶层字段）
> - `docs/specs/generator-rules.md` — AI 对话游戏提示词与世界书生成器规格（原文）
> - `docs/specs/landing-page-prompt.md` — 引导页 HTML 生成提示词（原文）

---

## 1. 目标与范围

### 1.1 核心目标

- 把一整本长篇小说（如《三国演义》全本）交给工具，工具自行分块、逐段推进。
- 从文本中提取四类结构化事实：**人物与关系**、**情节与事件**、**设定与世界观**、**特殊设定**（异能规则、架空概念等独特设定）。
- 将事实写成可读的 Markdown 档案，**长文场景下逐块增量更新**，不等全书跑完才出结果。
- 基于档案与生成器规则，**先生成提示词与世界书，再转化为 JSON**：
  1. **核心提示词**（对应 JSON `ppt`）：按生成器规格的固定 10 模块生成，小百科与记忆模块按设定卡开关可选追加；
  2. **世界书词条**（对应 JSON `world_book`）：按"词条 / 触发关键词 / 世界书内容 / 阶段 / 关联词条"格式生成，转为风月词条结构；
  3. **引导页 HTML**（对应 JSON `descr` + `builtCss`）：TAB 页 + 动态特效 + SVG 氛围动画 + 自定义角色表单 + 复制开场输入按钮；
  4. **组装风月游戏包 JSON**：按样例的 40 字段结构填充、校验、导出。
- 支持单本、多本、目录批量；任务自动流转，支持一键全自动与分步干预两种玩法。

### 1.2 关键约束

- LLM 采用 **BYOK（Bring Your Own Key）**：用户在界面填自己的 `base_url` / `api_key` / `model`，走 OpenAI 兼容的 `/chat/completions`。工具本身不内置任何密钥。
- 可配置多个 LLM 配置（profile），支持主备切换与失败自动切换。
- 全流程可断点续跑，进程重启不丢进度。
- 自动化不等于黑盒：所有中间结果可见、可改、可重跑。
- 生成器规则中"分回合输出"是给人类对话的交互约定；工具内部改成**结构化多阶段流水线**，保证可控与可续跑，但最终产物内容严格遵循规则（模块齐全、占位符全部替换、面板"表情+字段"、世界书不含运行规则）。

### 1.3 非目标（本期不做）

- 不做小说抓取、不做内容分发。
- 不做图谱可视化前端渲染（事实以结构化 JSON 存储，图谱为后续扩展）。
- 不做文本续写小说本身；剧本化改写属于产物生成，不是续写原作。
- 不生成图片/音频素材文件；`bgimg` / `cover_img` / `bg_music` 等字段默认留空或填占位 URL，由用户后续在平台侧替换。

---

## 2. 术语表

| 术语 | 含义 |
| ---- | ---- |
| Book | 一本书，一个输入文件（.txt / .md），对应一个输出档案目录 |
| Chunk | 分块后的一个分析单元，带序号、字符区间、token 估算值 |
| Fact | 一条被提取的事实，属于四类之一，带唯一 key 和证据（来源块） |
| 增量更新 | 每完成一个 Chunk，就把新事实合并进 Fact 库，并刷新对应 Markdown |
| Prompt | 核心提示词，产物之一，对应风月 JSON 的 `ppt` 字段 |
| WorldBook | 世界书词条集合，产物之一，对应风月 JSON 的 `world_book` 数组 |
| LandingPage | 引导页 HTML，产物之一，对应风月 JSON 的 `descr` / `builtCss` |
| Package | 风月平台游戏包 JSON，由 Prompt + WorldBook + LandingPage + 默认配置组装而成 |
| Profile | 一组 BYOK LLM 连接配置（base_url + key + model + 参数） |
| Job | 一次分析任务，绑定若干 Book，驱动 Chunk 队列与产物生成 |
| 自动切换 | 任务层：跑完自动进入下一本/下一块/下一产物；模型层：失败自动切到备用 Profile |

---

## 3. 总体架构

```
┌────────────────────────────────────────────────────────────────────────┐
│  Vue 3 前端 (Vite + TypeScript + Pinia + Element Plus)                   │
│  书籍导入 · Profile 管理 · 进度中心(SSE) · 事实浏览 · MD 预览              │
│  · 提示词/世界书 预览编辑 · 引导页预览 · 游戏包 JSON 预览导出                │
└────────────────────────────────┬───────────────────────────────────────┘
                                 │ HTTP / SSE
┌────────────────────────────────▼───────────────────────────────────────┐
│  Go 后端 (单二进制， net/http + Gin)                                      │
│  ┌────────┐ ┌────────┐ ┌──────────┐ ┌──────────┐ ┌───────────────────┐ │
│  │ API 层 │ │ 调度器 │ │ 分析引擎 │ │ MD 渲染器│ │ 产物流水线          │ │
│  │REST/SSE│ │Job/队列│ │分块+提取 │ │分类档案  │ │提示词→世界书→引导页 │ │
│  └────────┘ └───┬────┘ └────┬─────┘ └────┬─────┘ │→JSON 组装器        │ │
│                 │           │            │       └─────────┬─────────┘ │
│        ┌────────▼────────────▼────────────▼─────────────────▼───────┐  │
│        │  持久化层：SQLite (纯 Go 驱动，无 CGO)                          │  │
│        │  books/chunks/facts/aliases/jobs/artifacts/profiles           │  │
│        └──────────────────────────────────────────────────────────────┘  │
│        ┌──────────────────────────────────────────────────────────────┐  │
│        │  规则与模板资产：docs/specs/*.md · docs/samples/*.json         │  │
│        └──────────────────────────────────────────────────────────────┘  │
│                 │                                                       │
│        ┌────────▼────────┐                                              │
│        │ LLM 客户端       │  OpenAI 兼容 /chat/completions                │
│        │ BYOK + 主备切换  │  限流 · 重试退避 · token 计量                  │
│        └─────────────────┘                                              │
└─────────────────────────────────────────────────────────────────────────┘
```

- 后端编译为**单个可执行文件**，同时提供 API 和托管前端静态资源。
- 任务进度用 **SSE** 推给前端（比轮询轻，断线可重连续传）。
- SQLite 用 `modernc.org/sqlite` 纯 Go 实现，避免 CGO 交叉编译麻烦。
- 生成器规则与引导页提示词作为**可替换的 prompt 模板文件**，不硬编码在 Go 里；用户可在界面编辑模板。

---

## 4. 核心流水线（端到端）

```
导入 Book
  → 预处理（编码归一、去水印/广告行、章节切分）
  → Chunk 规划（按 token 预算切块，带重叠）
  → 阶段一 · 分析（逐 Chunk 循环）：
      1. 取该 Chunk 文本 + 上下文（前一块滚动摘要 + 相关 Fact 精简摘要）
      2. 组装 Prompt 调 LLM（OpenAI 兼容）
      3. 解析 JSON → 本块事实增量（新增/更新/删除建议）
      4. 身份归并（别名对齐、实体去重）→ 合并进 Fact 库
      5. 冲突处理（新事实 vs 旧事实）
      6. 刷新 Markdown 档案（只重写受影响的分类文件）
      7. 记录进度、发事件、自动进入下一块
  → 阶段二 · 构思（对齐生成器"第一阶段/第二阶段"）：
      8. 从 Fact 库提炼故事框架：主角雏形 + 核心冲突雏形 + 世界观基调
      9. 生成 2-3 个差异化创作方向（剧情走向/玩法侧重/世界观细节）
      10. 锁定方向后确认五项核心信息：主角/核心冲突/关键NPC/世界观基调/玩法倾向
          → 产出"故事设定卡"（结构化 JSON，作为后续所有生成器的唯一输入）
  → 阶段三 · 生成产物（对齐生成器"第三阶段"，但改为流水线而非对话回合）：
      11. 核心提示词（ppt）：按固定 10 模块生成，小百科/记忆模块按开关追加，模板占位符全部替换
      12. 世界书词条（world_book）：按格式逐条生成 → 转为风月词条结构
      13. 文风铁律（post_tx）：可复用提示词中的描述规则，或单独强化生成
      14. 引导页 HTML（descr / builtCss）：TAB 页 + 动态特效 + SVG 氛围动画
          + 自定义角色表单（姓名/性别/年龄/身份/背景/样貌必填）
          + 复制按钮生成"自定义信息 + 开始第一幕剧情."
  → 阶段四 · 组装与导出：
      15. JSON 组装器：按风月 40 字段模板填充 ppt/world_book/descr/builtCss/...
      16. 校验：字段完整性、词条上限、表情+字段合规、JSON 合法性
      17. 导出 .json（单文件，可直接导入风月平台）
  → 全书完成 → 生成索引 MD / 统计报告
```

**设计要点**：Markdown 是 Fact 库的**投影**，不是唯一数据源。事实先结构化入库，MD 由库渲染生成；产物由 Fact 库 → 故事设定卡 → 各类生成器产出。任何一环都可单独重跑。

---

## 5. 分块策略（"分成自己适合的长度"）

### 5.1 自适应切分规则（按优先级）

1. **优先按章节边界**：识别 `第X章 / 卷X / 回X` 等标题，章节作为天然单元。
2. **章节过长再按段落切**：目标 token 由 Profile 配置（默认 6000 tokens 输入预算）。
3. **段落过长按句子切**：保证不截断语义。
4. **重叠窗口**：相邻块保留 200~300 tokens 重叠，避免人物首次介绍、事件因果跨块丢失。

### 5.2 Token 估算

- 中文按 `字符数 × 1.5 ≈ tokens` 粗估（可在设置里调整系数）。
- 切块时预留：系统 Prompt + 事实摘要 + 输出预算的空间，防止超出模型上下文。
- **输出预算不设人为上限**：产物生成（核心提示词/世界书/引导页）的 `max_tokens` 默认放开到模型上下文上限（当前配置 131072，DeepSeek 上限 384K）。引导页 HTML 允许到 8W 字，不因控制成本压缩篇幅——篇幅不足会导致长文设定读不进、正文被挤掉。分块输入预算（6000 tokens）仅用于拆书，与产物输出预算是两回事。

### 5.3 上下文注入

每个 Chunk 调用时附带：

- 书籍元信息（书名/作者）；
- 前一块的简短摘要（滚动摘要，长度受控）；
- 当前 Fact 库中与本块相关的实体**精简摘要**（不是全量，避免膨胀）；
- 该 Chunk 在全书中的位置（第几章/第几块/共几块），让模型知道进度。

**逐块独立分析（当前实现）**：每块分析只把当前块文本送给模型，不携带滚动摘要或历史事实，单块 token 消耗恒定、不随书长膨胀。每块产出的结构化事实直接落库（facts 表）与类型证据（genre_signals）。全部块分析完成后，设定卡直接读取结构化事实档案生成，不再生成滚动摘要这一中间产物。

- 断点续跑只补未完成的块；已完成块与事实不重复处理。---

## 6. 事实模型（提取内容）

### 6.1 四类事实

**A. 人物与关系 (character / relation)**

- 人物：规范名、别名列表（小名/字号/别称如"宝玉""贾二爷""颦儿"全部收集）、阵营/势力、身份、性格、背景身世、外貌、关键经历、首次出现位置、状态变化。
- **身体数据（真实感铁律）**：身高体态、面色气色、健康状况、伤痕胎记、声音、举止气度等，原文提到什么就如实抓什么，缺的留空、绝不臆造。人物是玩家要扮演/互动的对象，必须是真实的人而非纸片人。年龄用原文表述（如"年过半百"）不强行换算。
- 人物字段进入结构化 `payload.body` 对象；滚动摘要五节中的"人物"节强制保留这些字段；brief 的 `protagonist`/`key_npcs` 与核心提示词第 3 模块也完整写入。
- 关系：主体、客体、关系类型（君臣/父子/师徒/盟友/敌对/恋慕…）、描述、证据块。

**B. 情节与事件 (event)**

- 事件标题、发生章节、时间线位置、地点、参与者、起因、经过、结果、因果关联、证据块。

**C. 设定与世界观 (setting)**

- 分类（六选一）：地理 / 势力 / 制度 / 组织 / 风俗 / 物品。名称、描述、规则(数组)、证据块。
- **不要只抓地点**：社会结构、权力格局、身份阶层、礼法制度、经济形态、时代氛围、价值观念、宗教信仰、习俗惯例都要提取——对 AI 对话游戏这些比地点更重要。
- `rules` 有就写（禁忌/惯例/约束/因果），不要明明有规则却留空数组。原文没有的不编。

**D. 特殊设定 (special)**

- 专门捕捉**超常能力或独特因果法则**：异能/功法/血脉/神器能力/架空概念/独特机制。
- 字段：名称、类型、规则细则、限制与代价、来源、典型表现、证据块。
- **与 setting 互斥去重**：静态物品、书籍题名、普通歌词归 setting；同一件事只记一次，能力机制已写进 setting.rules 就不要再建 special 条目。
- **跨类去重**：有名字的具体角色/神仙（神瑛侍者、警幻仙子、癞头僧等）只作为 character 记一次，不得再作为 special 重复；special 只记规则/机制/概念本身（还泪之说、通灵宝玉变形规则）。代码层 `entityExists` 兜底拦截。

### 6.2 每条事实的通用字段

```
id, book_id, kind, canonical_key, aliases[], payload(JSON),
evidence: [{chunk_id, chapter, quote}],   // 可追溯
confidence, status(active/superseded/conflict),
created_at, updated_at
```

### 6.3 身份归并（长文关键）

- 同一人物在不同块可能写作"孔明""诸葛亮""卧龙"：维护 `aliases` 表。
- Prompt 要求模型显式输出别名，并优先复用已有实体的 `id`。
- 后端再做一层**归一化**：精确 key 匹配 → 别名匹配 → 编辑距离模糊匹配（阈值可配，默认 0.85）。
- 无法确定的候选进入"待确认"状态，输出到 MD 的"存疑"区，不静默合并。

### 6.4 冲突处理

- 新块事实与旧事实矛盾时，不直接覆盖：保留旧记录为 `superseded`，新记录标 `active`，并在 MD 中同时呈现"原记载 / 后续修订"，各自带证据。
- 可选策略（配置）：`keep-both`（默认）/ `llm-adjudicate`（让模型判断）/ `human-review`（进待确认区）。

---

## 7. 增量更新 Markdown（中间档案）

### 7.1 输出目录结构

```
output/<书名>/
  ├── 00-总览.md              # 书籍信息 + 统计 + 索引
  ├── 01-人物.md              # 人物档案（按势力/登场顺序分组）
  ├── 02-关系.md              # 关系清单
  ├── 03-事件.md              # 事件时间线
  ├── 04-设定.md              # 世界观设定
  ├── 05-特殊设定.md          # 异能/架空概念等独特设定
  ├── 99-存疑.md              # 未确认的合并/冲突（可选）
  └── package/                # 下游产物（见第 8 节）
      ├── story-brief.json    # 阶段二：故事设定卡
      ├── prompt.md           # 阶段三：核心提示词（ppt）
      ├── worldbook.md        # 阶段三：世界书词条（人读版）
      ├── landing.html        # 阶段三：引导页（可独立预览）
      ├── styles.css          # 阶段三：引导页样式（builtCss）
      └── <游戏名>.json       # 阶段四：风月游戏包（可导入）
```

### 7.2 更新机制

- 每个事实类型对应一个 MD 文件。某块完成后，只重写**本块实际影响到**的文件。
- 渲染器从 Fact 库按类型查询 `active` 事实，生成带证据引用的 Markdown。
- 写入采用**临时文件 + 原子重命名**，防止中途崩溃留下半截文件。
- 顶部维护"最后更新至：第 N 块 / 共 M 块"的进度标记，用户随时能看到档案新鲜度。
- 提供设置：`full_rebuild`（每次全量重渲，简单可靠，默认）/ `section_patch`（只替换变更段落，适合超长档案）。

---

## 8. 下游产物生成（核心提示词 → 世界书 → 引导页 → 风月 JSON）

> 本章是产物主线。规则来源见 `docs/specs/generator-rules.md`，引导页提示词见 `docs/specs/landing-page-prompt.md`，字段基准见 `docs/samples/game-package-sample.json`。

### 8.1 阶段二：故事设定卡（生成的唯一输入源）

从 Fact 库汇总，产出结构化 `story-brief.json`，对齐生成器第二阶段的五项确认：

| 字段 | 来源 | 说明 |
| ---- | ---- | ---- |
| `protagonist` | 主角/核心 character 事实 | 姓名/别名、年龄、性别、身份、背景、外貌、身体数据(body)、性格、初始状态、核心诉求、阵营 |
| `core_conflict` | event + 主角诉求 | 冲突类型、触发点、核心目标 |
| `key_npcs[]` | 高频 character + relation 事实 | 每人姓名/别名/年龄/性别/身份/背景/外貌/身体数据(body)/性格/与主角关系/自身诉求/阵营 |
| `world_tone` | setting + special 事实 | 时代(era)、场景(scenes)、社会结构、权力格局、信仰价值观、礼法习俗、时代氛围、可运行规则(rules，写成"条件→结果")、文风 |
| `gameplay` | 由 special + event 推断 | 游戏类型、核心玩法逻辑、玩家操作方式 |
| `core_attributes[]` | 内部分析 | 3-5 个可量化属性，拒绝套模板 |
| `phases[]` | 内部分析 | 3-4 个阶段，每阶段核心任务 |
| `entry_types[]` | 内部分析 | 需创建词条的元素（NPC/地点/道具/事件/DLC/次要设定） |
| `theme_checks[]` | 内部分析 | 2-3 条主题专属校验规则 |
| `panel_plan` | 玩法适配判定 | 是否需要战斗/装备模块、是否需要批量管理面板、各面板字段清单 |

- 用户可在阶段二**编辑故事设定卡**（改名、调属性、增删 NPC），后续所有生成器以编辑后的版本为准。
- 差异化创作方向（2-3 个）作为设定卡的备选版本，用户选其一锁定。

### 8.2 阶段三-A：核心提示词（`ppt`）

- 按生成器规格的**固定 10 模块**生成：AI角色 / 禁止行为 / 人物设定 / 世界背景 / 运行规则 / 描述规则 / 独立面板设置 / 思维链 / 输出格式 / 开局规则；小百科与记忆模块为可选附加节，仅当设定卡对应开关开启时追加。
- 模板中所有【占位符】必须由故事设定卡的实际值替换，**校验无残留占位符**。
- 面板生成严格遵循规则：
  - **只输出面板成品，不输出"面板生成逻辑"这类设计说明**——前期分析/内容定义/归类原则/自适应规则/动态拓展规则/美化排列等是生成前内化的判断依据，不写进 `ppt` 正文；第 7 节直接从具体面板结构（`7.1 玩家面板 / 7.2 互动角色面板 / 7.3 批量管理面板`）开始；
  - 每个数据项"表情+字段"格式；
  - 人物类面板末尾带 `🔧 自动拓展组`；
  - 互动角色面板每人独立、仅当前在场；
  - 无战斗/装备则不生成对应模块；
  - 有批量管理对象则生成对应批量面板。
- 产物为 Markdown 文本，存入 `prompt.md`，并写入 JSON 的 `ppt` 字段。

### 8.3 阶段三-B：世界书词条（`world_book`）

**生成格式**（人读版 `worldbook.md`）：

```
词条：【名称】（类型：NPC/地点/道具/事件/DLC/次要设定）
触发关键词：【关键词1】【关键词2】（全词匹配，禁用通用虚词）
世界书内容：【150-2000字】
阶段：【对应剧情阶段，非阶段性元素可不填】
关联词条：【关联词条名称/无】
```

**映射到风月 `world_book` 结构**（每条 12 字段）：

| 字段 | 值 | 来源 |
| ---- | -- | ---- |
| `group` | `""` | 默认 |
| `match_type` | `2` | 默认（多关键词匹配） |
| `key` | `_or_` + 关键词用 `@wb@` 连接 | 由"触发关键词"生成 |
| `key_region` | `2` | 默认 |
| `value_type` | `0` | 默认 |
| `value` | `词条："名称"（类型：...）\n触发关键词：...\n世界书内容：...` | 由生成内容拼接 |
| `value_configs` | `[]` | 默认 |
| `value_region` | `1` | 默认 |
| `sort` | `0` | 默认 |
| `depth` | `0` | 默认 |
| `probability` | `100` | 默认 |
| `enable` | `true` | 默认 |

- 条数上限 1000，单条字数上限 20000（规格约束），在组装时校验。
- **世界书不含任何 AI 运行规则**（规格铁律），组装前做一次规则内容扫描。
- 知名 IP 固有元素不建词条；只有自定义设定才建词条。

### 8.4 阶段三-C：引导页 HTML（`descr` / `builtCss`）

- 提示词原文见 `docs/specs/landing-page-prompt.md`，作为独立生成器调用。
- 产物要求：
  - 单文件 HTML，内联或外联 CSS（外联部分写入 `builtCss`）；
  - **TAB 页**：世界观 / 主要人物简介 / 剧情玩法简介 / 自定义角色设定；
  - 情绪化、戏剧化、有感染力的文案，突出剧本闪光点；
  - 动态特效 + **SVG 动画**渲染氛围感，配色适配剧本主题；
  - 禁止模板化，每个游戏全新设计；
  - 自定义角色表单必填：姓名、性别、年龄、身份、背景、样貌；按游戏内容可增加字段；
  - 表单下方"复制"按钮：拼接 `自定义信息 + "开始第一幕剧情."` 写入剪贴板，作为开场输入。
- 产物存 `landing.html` + `styles.css`，分别写入 JSON 的 `descr` 与 `builtCss`；用户也可选择只导出独立 HTML 文件供预览。
- 安全约束：HTML 生成后做一次净化（禁 `script` 外链、禁远程执行），避免导入平台时出风险。

### 8.5 阶段四：风月游戏包 JSON 组装

**字段映射基准**（样例共 40 字段）：

| 字段 | 来源 |
| ---- | ---- |
| `app_name` | 故事设定卡标题 / 书名 |
| `ppt` | 8.2 生成的核心提示词 |
| `world_book` | 8.3 生成的词条数组 |
| `post_tx` | 文风铁律（可由 `ppt` 描述规则强化生成） |
| `descr` | 8.4 引导页 HTML |
| `builtCss` | 8.4 引导页 CSS |
| `sum_info` | 由故事设定卡生成的简介（样例为三段角色视角简介） |
| `lbls` | 由题材自动打标签（`[{name, id(uuid), type:"app"}]`） |
| `greet_st` | 默认 `选择一段开场白` |
| `def_msg_cnt` | 默认 `6` |
| `lc` | 默认 `zh-Hans` |
| `tmp_val` | 默认 `default` |
| `mod_permission` | 默认 `4` |
| `preset_chats` / `ban_wd` / `sugg_ques` / `re_replaces` / `shortcut_commands` / `img_book` | 默认空数组 |
| `ext_cfg` / `sug_q_aa` | 默认 `{"enabled": true}` |
| `ai_summary_config` / `ext` / `ai_variable_tmpl` / `ai_v_json` / `ai_variable_prompt` / `pre_text` / `cover_sm` | 默认空 |
| `cat` / `pst_type` / `kind` / `ref_id2` / `show_scope` | 默认整数值（0/1/1/1/0） |
| `dcm` / `anon` / `is_available_not_public` | 默认布尔值 |
| `bgimg` / `cover_img` / `bg_mobile` / `bg_music` | 默认空或占位，用户后续在平台侧替换 |

- 组装器用**样例 JSON 作为默认模板**，只覆盖需要生成的字段，避免遗漏字段。
- 导出前校验：JSON 合法性、必填字段、词条上限、占位符残留、`descr` 非空。
- 产物落库为 `artifacts` 记录，并写出 `package/<游戏名>.json`，可直接在界面下载。

### 8.6 自动化与可控的平衡

- 产物生成支持三种触发：
  - **全自动**：分析完成后自动走完构思→提示词→世界书→引导页→JSON 组装。
  - **半自动（默认推荐）**：分析全自动；阶段二设定卡需用户确认/编辑，其余自动生成。
  - **手动**：用户逐阶段发起生成、逐阶段确认。
- 每个产物可**编辑后覆盖**、可**单独重新生成**、可**删除**，不影响原始 Fact 库。
- 提示词模板与引导页提示词可在界面编辑，改后对该书重生成生效。

---

## 9. 运行模式与自动切换

### 9.1 三种导入模式

| 模式 | 说明 |
| ---- | ---- |
| 单本 | 指定一个文件路径 |
| 多本 | 文件列表（界面多选） |
| 目录 | 扫描目录下所有 .txt/.md，可配包含/排除规则、递归深度 |

### 9.2 任务调度

- Job 把选中的 Book 展开成 Chunk 队列，**按书串行**（保持上下文连续），**跨书可并行**（worker 数可配，默认 1）。
- 跑完一块自动下一块，跑完一本自动下一本；产物阶段同理，跑完一个自动下一个。
- 单块失败：指数退避重试（默认 3 次）；仍失败则标记该块 `failed`，**跳过继续后续块**，不让一本书卡死整个队列。
- 支持暂停/继续/取消；暂停点保留在 SQLite。

### 9.3 模型自动切换（Profile failover）

- Profile 可按优先级排序。主 Profile 连续失败达到阈值（默认 2 次）→ 自动切到下一个可用 Profile。
- 可为不同阶段指定不同 Profile：分析用模型 A、提示词/世界书用模型 B、引导页 HTML 用擅长前端的模型 C。
- 每个 Profile 独立限流（RPM）和超时，避免把某个 key 打到限流。

---

## 10. 全程自动化 × 用户可控

### 10.1 自动化链路

一键任务 = `导入 → 分块 → 逐块提取 → 增量更新 MD → 故事设定卡 → 核心提示词 → 世界书 → 引导页 HTML → 组装风月 JSON → 导出`。

用户点一次"开始"，之后自动流转到完成；中途无需值守。

### 10.2 可控点清单（每一步都可干预）

| 环节 | 可控内容 |
| ---- | -------- |
| 导入 | 单本/多本/目录、文件筛选 |
| 分块 | 目标 token、重叠窗口、切分粒度 |
| 提取 | 四类事实开关、Prompt 模板、身份归并阈值 |
| 分析过程 | 暂停/继续/取消、查看每块提取结果、修正或删除事实 |
| 故事设定卡 | 选择创作方向、编辑主角/NPC/冲突/玩法/属性/阶段 |
| 产物生成 | 提示词/世界书/引导页模板编辑、自动/半自动/手动模式 |
| 产物 | 编辑内容、单条重生成、删除 |
| 模型 | Profile 增删改、主备切换、阶段指定模型 |
| 重跑 | 单块重跑、单产物重跑、单本重跑、从断点续跑、强制全量重建 MD |
| 导出 | 选择导出 JSON / 独立 HTML / MD，字段微调 |

---

## 11. 可查看进度

### 11.1 进度层次

1. **任务级**：当前阶段（导入/分块/分析/构思/提示词/世界书/引导页/组装/导出）、总体百分比。
2. **书籍级**：第几本/共几本、该书块进度 `N/M`、当前章节、成功/失败/跳过计数。
3. **产物级**：提示词/世界书条目/引导页/游戏包生成进度 `N/M`、当前对象。
4. **成本级**：累计 token 用量、按 Profile 的调用次数与估算费用。

### 11.2 技术实现

- 后端通过 **SSE** `GET /api/jobs/:id/events` 推送事件：`stage_start / chunk_done / chunk_failed / brief_ready / prompt_done / worldbook_entry_done / landing_done / package_done / job_done` 等。
- `job_events` 表落盘所有事件，前端断线重连后可从最后一条事件续传。
- 前端**进度中心**页面：阶段时间线 + 进度条 + 实时日志流 + 当前块/产物卡片 + 成本面板。

---

## 12. BYOK 配置

### 12.1 Profile 字段

```
name, base_url, api_key, model,
temperature, max_tokens, timeout_ms, rpm_limit,
priority, enabled, retry_count, api_mode(chat|responses)
```

- `base_url` 填 OpenAI 兼容根地址，例如 `https://api.example.com/v1`。
- 请求路径固定拼接 `/chat/completions`，用标准 `Authorization: Bearer <key>`。
- 首期实现 `chat` 模式，`responses` 模式预留开关。

### 12.2 密钥安全

- `api_key` 在 SQLite 中加密存储（AES-GCM，密钥由本机生成并保存在配置文件，不入版本库）。
- 前端展示时打码，仅在用户主动编辑时可改。
- 不写日志、不回显到 SSE 事件。

---

## 13. 数据模型（SQLite）

```sql
CREATE TABLE books (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL, file_path TEXT NOT NULL, file_hash TEXT,
  char_count INTEGER, chunk_count INTEGER DEFAULT 0,
  status TEXT DEFAULT 'pending',  -- pending/analyzing/done/failed
  created_at TEXT, updated_at TEXT
);
CREATE TABLE chunks (
  id INTEGER PRIMARY KEY, book_id INTEGER NOT NULL, seq INTEGER NOT NULL,
  char_start INTEGER, char_end INTEGER, token_est INTEGER, chapter TEXT,
  overlap_prev INTEGER DEFAULT 0,
  status TEXT DEFAULT 'pending',  -- pending/processing/done/failed/skipped
  retries INTEGER DEFAULT 0, summary TEXT, error TEXT,
  UNIQUE(book_id, seq)
);
CREATE TABLE facts (
  id INTEGER PRIMARY KEY, book_id INTEGER NOT NULL,
  kind TEXT NOT NULL,             -- character/relation/event/setting/special
  canonical_key TEXT NOT NULL, aliases_json TEXT DEFAULT '[]',
  payload_json TEXT NOT NULL, evidence_json TEXT DEFAULT '[]',
  status TEXT DEFAULT 'active',   -- active/superseded/conflict/pending
  confidence REAL DEFAULT 1.0,
  first_chunk_id INTEGER, updated_chunk_id INTEGER,
  created_at TEXT, updated_at TEXT,
  UNIQUE(book_id, kind, canonical_key)
);
CREATE TABLE aliases (
  id INTEGER PRIMARY KEY, book_id INTEGER NOT NULL,
  alias TEXT NOT NULL, fact_id INTEGER NOT NULL, UNIQUE(book_id, alias)
);
CREATE TABLE artifacts (
  id INTEGER PRIMARY KEY, book_id INTEGER NOT NULL,
  type TEXT NOT NULL,             -- brief/prompt/worldbook/landing/package
  title TEXT, payload_text TEXT, payload_json TEXT,
  status TEXT DEFAULT 'draft',    -- draft/ready/exported
  source_refs_json TEXT DEFAULT '[]',
  created_at TEXT, updated_at TEXT
);
CREATE TABLE jobs (
  id INTEGER PRIMARY KEY, type TEXT,
  book_ids_json TEXT, profile_ids_json TEXT, settings_json TEXT,
  status TEXT DEFAULT 'queued',   -- queued/running/paused/done/canceled
  current_book_id INTEGER, current_chunk_seq INTEGER,
  processed_chunks INTEGER DEFAULT 0, total_chunks INTEGER DEFAULT 0,
  processed_artifacts INTEGER DEFAULT 0, total_artifacts INTEGER DEFAULT 0,
  created_at TEXT, started_at TEXT, finished_at TEXT
);
CREATE TABLE job_events (
  id INTEGER PRIMARY KEY, job_id INTEGER NOT NULL,
  ts TEXT, level TEXT, message TEXT, data_json TEXT
);
CREATE TABLE llm_profiles (
  id INTEGER PRIMARY KEY, name TEXT, base_url TEXT, api_key_enc TEXT,
  model TEXT, params_json TEXT, priority INTEGER DEFAULT 0,
  enabled INTEGER DEFAULT 1, fail_count INTEGER DEFAULT 0
);
CREATE TABLE settings (key TEXT PRIMARY KEY, value_json TEXT);
```

- 幂等保证：事实以 `(book_id, kind, canonical_key)` 唯一，重复分析同一块只会更新不会重复插入。
- WAL 模式 + 定时 checkpoint，兼顾并发读和崩溃恢复。
- `artifacts.payload_text` 存提示词/HTML 等长文本，`payload_json` 存设定卡/词条/游戏包等结构化内容。

---

## 14. API 设计（REST + SSE）

| 方法 | 路径 | 说明 |
| ---- | ---- | ---- |
| POST | `/api/books` | 导入书籍（single/multi/directory），返回 books |
| GET | `/api/books` | 书籍列表（含进度） |
| GET | `/api/books/:id` | 书籍详情 + chunk 进度 + 事实统计 |
| DELETE | `/api/books/:id` | 删除书籍及其档案 |
| POST | `/api/jobs` | 创建并启动分析任务（可含产物生成配置） |
| GET | `/api/jobs` | 任务列表 |
| POST | `/api/jobs/:id/pause` · `/resume` · `/cancel` | 任务控制 |
| GET | `/api/jobs/:id/events` | **SSE** 实时进度/日志 |
| GET | `/api/jobs/:id/progress` | 当前进度的快照（轮询兜底） |
| GET | `/api/books/:id/facts?kind=&status=` | 事实查询（分页/筛选/编辑） |
| PUT | `/api/facts/:id` · DELETE | 事实修正/删除 |
| POST | `/api/books/:id/chunks/:seq/retry` | 单块重跑 |
| GET | `/api/books/:id/markdown/:file` | 读取/预览生成的 MD |
| POST | `/api/books/:id/rebuild-md` | 从 Fact 库重建全部 MD |
| GET | `/api/books/:id/brief` · PUT | 故事设定卡读取/编辑 |
| POST | `/api/books/:id/brief/generate` | 从 Fact 库生成故事设定卡（含 2-3 方向） |
| GET | `/api/books/:id/artifacts?type=` | 产物列表（brief/prompt/worldbook/landing/package） |
| POST | `/api/books/:id/artifacts/generate` | 分阶段生成（可指定 stage / 重生成范围） |
| PUT | `/api/artifacts/:id` · DELETE | 编辑/删除产物 |
| POST | `/api/artifacts/:id/export?format=json\|html\|md` | 导出产物 |
| POST | `/api/books/:id/package/assemble` | 组装风月游戏包 JSON |
| POST | `/api/books/:id/package/validate` | 校验游戏包（字段/词条/占位符） |
| GET/POST/PUT/DELETE | `/api/templates` | 提示词/引导页模板管理 |
| GET/POST/PUT/DELETE | `/api/profiles` | BYOK 配置 CRUD |
| POST | `/api/profiles/:id/test` | 连通性测试（发一条最小请求） |
| GET/PUT | `/api/settings` | 全局设置（并发、token 系数、重试策略等） |

---

## 15. 前端设计

- 技术栈：Vue 3 + Vite + TypeScript + Pinia + Element Plus。
- 页面：
  1. **仪表盘**：进行中的任务、进度概览、最近事件、成本统计。
  2. **书籍管理**：导入（单本/多本/目录三种 Tab）、书籍列表、分析状态、开始按钮。
  3. **LLM 配置**：Profile 增删改、打码展示 key、一键测试、优先级排序、启用开关。
  4. **进度中心**：阶段时间线 + 进度条 + 实时日志流（SSE）+ 当前块/产物卡片 + 暂停/继续。
  5. **事实浏览**：按四类筛选、搜索、查看证据来源、修正事实、存疑/冲突区。
  6. **MD 预览**：分文件查看渲染结果，显示"更新至第 N 块"。
  7. **故事设定卡**：展示/编辑五项核心信息与内部分析结果，选择创作方向。
  8. **产物工作台**：提示词预览编辑、世界书词条列表编辑、引导页实时预览（iframe）、游戏包 JSON 结构预览与校验结果。
  9. **模板管理**：编辑生成器规则模板与引导页提示词模板。

---

## 16. Prompt 设计要点

- **分析系统提示**：定义角色（小说档案分析师）、四类事实的严格 JSON Schema、只输出增量、必须给证据引用、不臆造。
- **分析用户提示**：当前 Chunk 文本 + 上下文摘要 + 已有实体清单（精简）+ 输出格式要求。
- **输出格式**：结构化 JSON（新增/更新/删除三类操作数组），`response_format: json_object`（若模型支持）。
- **特殊设定专项提示**：强调"异能规则、架空概念、独特机制"要记录细则、限制、代价，不混入普通设定。
- **构思提示**：输入 Fact 库摘要 → 输出故事设定卡 JSON（五项核心信息 + 内部分析结果 + 2-3 创作方向）。
- **核心提示词生成提示**：直接复用 `docs/specs/generator-rules.md` 的 3.2 节模板，填入故事设定卡，强制占位符全替换、模块齐全。
- **世界书生成提示**：复用生成器 3.5 节格式；强调触发关键词全词匹配、禁用通用虚词、世界书不含运行规则、单条 150-2000 字。
- **引导页生成提示**：原文见 `docs/specs/landing-page-prompt.md`；输出单文件 HTML，TAB 页 + SVG 动画 + 必填表单 + 复制开场输入按钮。
- **容错**：JSON 解析失败 → 用更严格的修复 Prompt 重试一次 → 仍失败则记录原始响应用于排查，该条标记 failed。

---

## 17. 可靠性设计

- **断点续跑**：Chunk/Artifact/Stage 状态机落盘，重启后从 `pending/failed` 继续；分析幂等。
- **失败隔离**：单块/单词条/单产物失败不影响整体；单本失败不影响队列后续书籍。
- **限流与退避**：Per-Profile RPM 限制 + 429/5xx 指数退避。
- **数据可重建**：MD、提示词、世界书、引导页、游戏包均由 Fact 库生成，随时可全量重建。
- **可观测**：job_events 记录每块/每产物的开始/结束/耗时/token 用量，便于估算成本。
- **内容合规**：世界书规则扫描（不含运行规则）、引导页 HTML 净化、占位符残留校验。

---

## 18. 实施里程碑

| 阶段 | 内容 | 产出 |
| ---- | ---- | ---- |
| M1 | Go 核心引擎：导入、分块、LLM 调用、JSON 解析、Fact 落库、MD 渲染；CLI 跑通一本书 | 命令行版端到端 |
| M2 | API + 调度器：Job/队列/自动切换/SSE/断点续跑/进度事件 | 可调用的后端 |
| M3 | 产物流水线：故事设定卡 → 核心提示词 → 世界书 → 引导页 HTML → 风月 JSON 组装与校验 | 可产出可导入的游戏包 |
| M4 | Vue 前端：九个页面接 API 和 SSE，引导页 iframe 预览 | 完整可用工具 |
| M5 | 增强：Profile failover 细化、MD section_patch、模板管理、打包发布 | 发布版 |

---

## 19. 待确认的问题

1. 输入文本编码/格式：是否只需要纯文本与 Markdown？是否需要处理 EPUB/PDF？
2. 世界书词条数量：由工具自动决定，还是用户设定目标条数？样例为 12 条。
3. 引导页素材：`bgimg` / `cover_img` / `bg_music` 等是否本期需要生成或预置，还是留空由用户在平台侧替换？
4. `post_tx` 文风铁律：是否复用 `ppt` 中的描述规则即可，还是需要单独强化生成？
5. 输出语言：默认中文（与输入一致）？
6. "自动切换执行"是否还包含别的含义（例如按时间段切换、多线并行）？当前理解为任务自动流转 + 模型失败自动切换。
7. 是否需要图谱可视化（本期为非目标，可后续加）？
