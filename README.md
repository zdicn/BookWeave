# BookWeave

小说 → 风月平台 AI 对话游戏包。Go 后端 + Vue 前端 + SQLite + BYOK LLM（OpenAI 兼容接口）。

## 启动

### 双击 EXE（最简单）

把下面三样放在**同一个文件夹**：

- `bookweave.exe`
- `web/dist/`（前端构建产物）
- `config.local.json`（BYOK 配置，可选；也可以进界面后在「设置」里填）

双击 `bookweave.exe` 即启动服务并自动打开浏览器（默认 <http://localhost:8080>）。
数据和产物会自动写在该文件夹的 `data/`、`output/` 下。界面右上角可切换深色/浅色主题（偏好本地保存）；窄屏时侧栏自动收起为图标栏。

> 命令行启动不想弹浏览器：`bookweave.exe serve --no-browser`。

### 从源码构建

```bash
# 1. 构建前端（首次 / 前端改动后）
cd web && npm install && npm run build && cd ..

# 2. 构建 EXE
go build -o bookweave.exe ./cmd/bookweave

# 3. 启动（无参数 = 启动服务并自动打开浏览器）
./bookweave.exe
```

`serve` 同时托管 REST API、SSE 进度流和 Vue 页面。若 8080 被占用：`./bookweave.exe serve --addr :18080`。

## 使用流程

1. **设置**：填入你的 OpenAI 兼容接口（Base URL / Key）。填完 Key 会自动从 `/models` 拉取模型列表并**默认选第一个**，模型以下拉框从接口返回的列表中选取（拉取失败时可切手动输入）；可加多个 Profile，按优先级自动切换。密钥只存本地 SQLite。
2. **书籍**：单本 / 多本 / 目录导入（txt/md）。导入面板点「选择文件 / 选择目录」调出浏览器文件选择器，选中后文件自动上传到 `data/uploads` 并填入路径、去重；可先预览匹配到的文件再导入，也保留手动输入本机路径。选目录时如需包含子目录，扫描方式选「递归子目录」。新建任务页支持书名搜索与全选/清空。系统按章节切分：一章一块，章节再长也不切碎；没有章节标题时整本一块。
3. **新建任务**：两种运行模式。
   - **批量无人值守**：选任意多本书一次提交，系统逐本跑完 逐块分析 → 设定卡 → 提示词/世界书/引导页 → 风月 JSON。自动选第一个创作方向和主要视角角色；已完成块与产物跳过，失败块自动熔断（连续 5 块失败则该书标记 `partial`，不生成产物，继续下一本）。可选任务类型（全流程 / 仅分析 / 仅生成产物）与阶段，支持强制重生成与可选记忆/小百科模块。
   - **人工引导**：进入「人工引导」页按 5 步推进：选书 → 分析全书 → 生成设定卡 → 选创作方向/玩家扮演角色 → 生成产物并打包。每步可查看产物、编辑设定卡、单独重跑。
4. **进度中心**：同时展示**整体进度**与**每本书进度**（块数 + 各产物阶段圆点 + JSON 路径）；支持暂停/继续/取消、续跑整批、重跑单本、从指定阶段（如「世界书」）续跑。服务重启后中断的任务标记 `interrupted`，续跑只补未完成部分。「当前书 / 当前任务」全局跟随，顶栏可手动切换或关闭跟随。
   - **任务队列**：卡片显示书名、生成阶段、模式、进度与时间，可按状态/书籍筛选。默认每本书只显示最新一条任务（活跃任务全部保留），勾选「显示全部历史」可展开旧任务；点「清理已结束的历史任务」可删除完成/失败/取消的记录（不影响产物与书籍）。
   - 同一本书同时只允许一个进行中的任务，重复提交会被拒绝，避免队列堆积与产物互相覆盖。
   - **逐块独立分析**：每块就是一章，只把当前章节文本送给模型，不携带历史摘要或已提取事实；分析完成后设定卡等产物直接读取结构化事实档案生成，不再额外产出滚动摘要。
5. **产物**：查看并编辑设定卡、核心提示词、世界书、引导页、事实库。
   - **主题分类来自拆书证据**：每块拆书时额外输出 `genre_signals`（时代/语体/社会形态/超自然/题材/频道语气/叙事视角 + 原文引用），累积成「类型证据」artifact。设定卡的 `category`（genre / subgenres / era / channel / narrative_mode / tropes / classification_basis / style_implication）必须引用这些逐块证据判定，禁止凭书名猜测；`classification_basis` 会写明"第几块/哪类证据/原文短句"。引导页与产物中心顶部直接显示分类。分类是硬约束：言情/古典世情绝不写成侦探刑侦，类型串味会在生成校验中判为不合格并自动重试。
   - **设定卡面向用户渲染**：默认按字段分节展示（类型判定、核心冲突、角色、创作方向、玩法等），创作方向/扮演角色可直接点选，支持「复制 Markdown」；需要改原始字段时切「编辑 JSON」。创作方向额外提供第四项「我的想法 / AI 推荐」：可填写自己的方向写入 `selected_direction`；留空或点「交给 AI 推荐」则清空选择，生成产物时自动采用 `directions` 第一项（推荐项）。点角色按钮写入 `selected_role`，「玩家自定义」可填写自己的想法写入 `custom_role_idea`（提示词/世界书/引导页据此预填），留空则自动按主角处理。后续产物只按所选方向与角色生成。
   - 玩家默认扮演主要视角角色；多视角/多主角（如《红楼梦》宝玉与十二金钗）时 `playable_roles` 列出 2-4 个可扮演角色，玩家可任选其一或选「玩家自定义」，其余角色成为互动 NPC。主角无法确定时也默认「玩家自定义」。
   - **面板规划**：设定卡 `panel_plan` 只做规划，正式游玩只生成玩家面板、当前在场互动人物面板（每人独立）、批量管理面板（仅多数量同类数据，如后宫/任务/经营）。不生成独立 NPC 人物卡、场景、道具、事件或设定面板；同类数据只在一个面板出现，装备/资源只在玩家面板，攻略/组队只在互动角色或批量面板。每个数据项必须「emoji+字段+数值/状态」；人物类面板（玩家面板、每个互动角色面板、批量管理面板中的人物子模块）末尾必须保留 `🔧 自动拓展组`，初始为空或占位，新增追踪数据只在此追加「emoji+字段」，不改主体结构；无战斗/装备/复杂系统时不生成对应模块，状态栏只放场景、时间与 1-2 项极简状态。
   - **小百科（可选）**：设定卡 `encyclopedia_module` 默认 `false`。在产物中心/人工引导的设定卡页勾选，或在批量任务里勾选「核心提示词启用小百科」，核心提示词末尾会追加一节小百科规则：每回合剧情结束后输出 100 字左右、主题契合的百科词条，使用简易清晰的 CSS 美化并保证对比度；关闭时提示词完全不含该模块。批量任务的 `settings.encyclopedia_module` 可覆盖设定卡值。小百科与记忆模块可同时开启，按「小百科 → 记忆模块」顺序追加并连续编号。
   - **记忆模块（可选）**：设定卡 `memory_module` 默认 `false`。在产物中心/人工引导的设定卡页勾选，或在批量任务里勾选「核心提示词启用记忆模块」，核心提示词末尾会追加「豆记 v3.3+ 时间增强版」：每回合末输出 `details` 短期/永久记忆表，支持 `/记忆`、`/存档`、`/清空`，含 7 条合成、10 条上限回收、时间跨度与地点转移等强制规则。关闭时提示词完全不含该模块。批量任务的 `settings.memory_module` 可覆盖设定卡值。
   - **文风只在核心提示词第 6 节**：生成提示词时从原文分别抽取「引号外叙述」与「引号内对白（带说话人）」样本，在第 6 节「描述规则」里归纳成两条线——行文风格与台词风格，按 2-3 类主要角色区分腔调，禁止全员同腔。文风不再单独产出，打包 JSON 也不含 `post_tx` 字段，避免两处规则重复或打架。
   - 改完设定卡后点「按当前设定卡重生成产物」，会提交一个异步任务重生成提示词 / 世界书 / 引导页 / 风月 JSON（不重新分析小说），进度在进度中心可见，完成后自动刷新产物页。
   - **只记录，不评论**：提取、设定卡、提示词、世界书、引导页全链路禁止 AI 的评价、赏析、道德判断、动机揣测和"这说明/可见/作者借此/体现了"一类说明文与总结陈词，只写事实与可执行规则。提示词与世界书生成后还会扫评论腔，命中即重试（否定句不误伤）。
   - 提示词与世界书内置规则校验：模块标题、占位符、面板折叠块、NPC 字段、thinking 标签、状态栏、世界书条数/长度/关键词、跨题材串味、评论腔；不合格自动重试。
   - 风月 JSON 保存在 `output/<书名>/package/<游戏名>.json`（相对 EXE 所在目录）。
   - 产物中心会显示**保存路径**、列出所有 JSON 版本（时间 / 大小），支持下载任一版本、打开文件夹、按当前产物**重新组装 JSON**（不调用 LLM）。

## CLI

```bash
bookweave import <文件...> [--recursive]
bookweave analyze <书> [--limit N] [--reanalyze]
bookweave brief|prompt|worldbook|landing|package|render <书>
bookweave run <书> [--limit N]
bookweave status [书]
bookweave serve [--addr :8080] [--web web/dist] [--no-browser]
bookweave                                      双击 EXE 用：启动并自动开浏览器
```

## API

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 健康检查 |
| GET | `/api/books` | 书籍列表（含分块/事实/产物数量） |
| GET | `/api/books/{id}` | 单本书详情 |
| POST | `/api/books/import` | 导入书籍（按章节分块） |
| POST | `/api/books/preview` | 预览待导入文件（不改数据库） |
| POST | `/api/pick` / `/api/pick/upload` | 本机路径选择 / 浏览器文件上传 |
| GET | `/api/books/{id}/chunks\|facts\|artifacts` | 分块 / 事实 / 产物列表 |
| POST | `/api/books/{id}/reset-chunks` | 重置失败分块以便重跑 |
| GET/PUT | `/api/books/{id}/artifacts/{type}` | 产物读取 / 编辑（brief/prompt/worldbook/landing） |
| GET | `/api/books/{id}/package` / `?name=` | 下载最新 / 指定版本风月 JSON |
| GET | `/api/books/{id}/packages` | 查看保存目录与所有 JSON 版本 |
| POST | `/api/books/{id}/package/rebuild` | 按当前产物重新组装 JSON |
| POST | `/api/books/{id}/package/reveal` | 在文件管理器中打开 JSON 目录 |
| POST | `/api/books/{id}/regenerate-products` | 按当前设定卡提交异步任务（提示词/世界书/引导页/JSON） |
| GET/POST | `/api/jobs` | 任务列表 / 提交 |
| GET | `/api/jobs/{id}` / `/api/jobs/{id}/events` | 任务详情（含每本书进度）/ 事件 |
| POST | `/api/jobs/{id}/pause\|resume\|cancel` | 任务控制 |
| POST | `/api/jobs/{id}/retry` | 断点续跑（可指定 `book_ids` / `from_stage` / `force`） |
| POST | `/api/jobs/clean` | 清理已结束的历史任务 |
| GET | `/api/events` | SSE 实时进度流 |
| GET/POST/PUT/DELETE | `/api/profiles` | BYOK 配置 CRUD |
| POST | `/api/profiles/models` / `/api/profiles/test` | 拉取模型列表 / 连通性测试 |
| GET/PUT | `/api/settings` | 全局设置 |
| POST | `/api/llm/test` | 临时配置连通性测试 |

## 目录

- `internal/chunker` 导入与分块 · `internal/analyzer` 逐块提取/产物生成
- `internal/scheduler` 任务队列与事件总线 · `internal/api` REST + SSE
- `internal/pipeline` 风月 JSON 组装 · `internal/store` SQLite 存储
- `web/` Vue 3 + Vite 前端 · `docs/DESIGN.md` 设计文档
- `docs/specs/` 生成器规则与引导页提示词 · `docs/samples/` 风月样例

密钥与运行数据：`config.local.json`、`data/`、`output/`、`web/dist/` 均已 gitignore。
