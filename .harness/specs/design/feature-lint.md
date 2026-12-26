# 功能设计：撰写约束验证（lint / harness）

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

对应 [PRD](../requirements/PRD.md) 的 FR-LINT。当前实现与验收目标的差距见[审查记录](../plans/review-2026-12-26.md)。

## 目标

为 AI 撰写论文提供「事前指导 + 事后验证」双层的撰写 harness：
`litkit init` 生成宿主工作目录的 `.litkit/`（使用地图 + 阈值配置）与 `.agents/skills/`（技能包），
**项目字段见 `manuscript-spec.yaml`**（`spec show` 查看生效值，写作前另读文件顶部十条规定）；
成稿后 `litkit verify` 按规则集机械化验证（事后兜底），输出"问题/修复/规则编号"三要素。

## 范围

### 包含
- `litkit init`：生成 `.litkit/`（AGENTS.md 使用地图 / verifier_models.json / litkit.db）
  与 `.agents/skills/`（litkit、academic-style、manuscript-format、citation-audit、observational-study），并按 `--type`/`--lang`
  生成 `.litkit/<type-lang>/manuscript-spec.yaml`（FR-LINT-01）
  - `--type review|empirical|qualitative|book|proposal` 论文类型 preset（阈值切换，规则代码零差异）
  - 实证、综述、质性支持 zh 与 en，书稿与标书仅支持 zh
  - `--journal` 目标期刊（写入 spec 的 `journal` 字段）
- 通用规则体系 R0-R10：每条规则含定义、违规示例、验证方法（A/S/M）、langs 标注（FR-LINT-04）
  - 中文检查标点、引号、冗余与措辞，启发式提示不能鉴定作者身份（FR-LINT-02）
  - 英文按已注册规则检查格式与措辞，未覆盖的语法由作者复核（FR-LINT-03）
  - 通用：编号层级、P 值/统计量/百分率、引用占位符、字数阈值
- `verify`：--lang/--mode（chapter/draft/final）/--rule/--skip，三要素报错（FR-LINT-05）
- M 类人工审查清单（FR-LINT-06）：由 `verify` 输出的 `manualChecklist` 字段承载，不落独立文件
- manuscript-spec.yaml 阈值配置：字数/引用数/章节/标题层级/引用样式（FR-LINT-07）
- 引用验证（LLM 评分，增量缓存）（FR-LINT-08，已实现一期 core）
  - Scorer 接口与 ScorerEngine（多模型扇出 + 增量缓存 + 优雅降级）
  - ExtractCiteSentences（引用句抽取，锚点前后找句末标点，跳过代码块/参考文献）
  - CheckNumericConsistency（Layer 0 数字集合规则，免费确定性检查）
  - citation_scores 表（SQLite 缓存，主键自然失效）
  - `litkit verify --report citation-refs` 输出
- 验证命令在终端运行（lint init 返回 next_steps）（FR-LINT-09）

### 不包含
- 中文文献库检索
- 期刊差异预设包（稿约不同，改 manuscript-spec.yaml 即可，YAGNI）
- **缺引用检测**（"某句该有引用却无引用"）：`ExtractCiteSentences` 是锚点驱动——以已存在的
  `[@citeKey]` 为锚点抽句，只能评"已有引用 ↔ 文献"的匹配度，无法判断某句是否**应当**有引用。
  R5.2 在 final 检查 `[待引证]`，R5.3 检查数量。漏引和证据适用范围仍需按 citation-audit 技能逐句核实。
- 不再单独渲染规则与清单。模板升级用 `init --refresh`，日常修改项目规范无需刷新。
  `litkit rules` 查询规则，`verify` 输出人工清单，项目规范字段定义可执行要求。

## 分层设计

### internal/lint
`spec.go`：ManuscriptSpec 类型 + yaml 解析/校验/默认值。
`harness.go`：`.litkit/` 目录生成 + `.agents/skills/` 分发（go:embed 模板）。
`verify.go`：规则函数注册表 + lint.Run() 纯函数入口（无 IO，CLI 是薄壳）。
服务层；verify 规则函数注册表已落地（FR-LINT-05）。

### templates（go:embed 编译进二进制）
根 `AGENTS.md` 的受管区块提示动笔前必读当前文种的规范。`internal/lint/templates/` 按任务提供以下内容。

| 入口 | 用途 |
|---|---|
| `<type-lang>/manuscript-spec.yaml` | 顶部十条规定适用于全文与局部修订。字段定义章节、阈值、规则等级与写作偏好 |
| `root-AGENTS.md` → `.litkit/AGENTS.md` | 按任务选择技能和参考文档，避免全量加载 |
| `litkit` / `citation-audit` | 检索、撰写、核验与交付 / 逐句查证 |
| `academic-style` / `manuscript-format` | 论证、统计取舍与表达 / 章节与图表 |
| `observational-study` | 研究事实表、观察性研究方案与知情同意书 |
| `verifier_models.json` | 可选引用评分配置 |

### 入口层
`litkit init` 支持类型、语言、子类型、期刊留档、可选研究事实表和刷新预览。用 `litkit spec show|validate|diff` 检查配置，用 `litkit verify` 核对稿件。

## 关键规则/约束

- **`.litkit/` 独立于 litkit 自身开发约束 `.harness/`**：宿主论文项目用 `.litkit/`，统一命名空间
- 规则集按文种、语言、模式及项目配置过滤。一次核验选择一种语言。
- **论文类型 = preset 阈值切换**：manuscript-spec.yaml 换阈值与章节清单，规则代码零差异
- **事前指导**由规范字段和按需读取的技能提供，AGENTS.md 用于导航；
  AI 写稿时遵守，事后 verify 兜底
- **单一事实源，无同步步骤**：改 yaml 阈值立即生效（不隐式覆盖用户手改），不存在需重新渲染的下游文件
- 验证方法三分类：A 自动 / S 半自动 / M 人工（FR-LINT-04）；M 类由 verify 的 `manualChecklist` 输出，不自动判 fail
- verify 报错含三要素：问题 / 修复 / 规则编号（FR-LINT-05）
- lint init 产物零外部文件依赖（go:embed）

## verify 实现要点（已落地）

- 通过 `litkit rules` 查询当前注册规则。A/S 表示检查方法，实际严重度由规则与项目配置共同决定。R5.6 至 R5.9 还需要查库或联网。
- **模式递增**：chapter（结构+章节字数区间 R10.2）→ draft（+数据/标点/引用）→ final（+字数/行文），高模式包含低模式全部规则
- **证据不足的显式出口**：R5.2 `[待引证]` 仅 final 模式判违规，chapter/draft 视为"待人工补文献"的
  合法中间态（写作中不得因占位判 fail，否则模型会删论断或改写空话规避）；
  R5.4 `[TODO]`/`[TBD]` 属作者备忘，draft 起即违规。二者原共用 R5.2，语义不同故拆分
- **Markdown 分段**：排除代码块/参考文献/表格后检查 Body；spec 定义 sections 时，
  首个 section 之前的封面字段排除，但**摘要节（摘要/中文摘要/Abstract）正文始终保留**
  （R8.2 摘要字数、R4.9 摘要禁引用依赖该段），且摘要标题豁免 R1.3 编号要求
- **图表引用语境（R1.8）**：仅把"见/如/于/、/（等引导词 + 图/表 N"视为引用，
  「代表1种」「发表3篇」等构词命中不再误报
- **纯函数设计**：lint.Run() 无 IO，接收文本与配置返回 Report；CLI 是薄壳（读文件 → Run → 输出 JSON）
- report 级 exitHint 有 pass、fix_and_rerun、manual_review 三值。error 需修复，warning 需复核。`--strict` 下需复核也退出 1。通用人工清单不会单独阻断。
- **引用评分（FR-LINT-08）**：`--report citation-refs` 在规则验证后额外执行，输出包含 enabled/models/results 的 JSON 块
  - 两层漏斗：Layer 0 数字集合规则（免费确定性）→ Layer 1 LLM 多模型评分
    - Layer 0 结果随每条评分输出 `unverifiedNumbers`（引用句中出现、摘要中找不到的数字），
      零网络零成本，仅作证据提示，不等于"幻觉"结论
    （原 embedding 语义预筛层已砍除：引用对由 `[@citeKey]` 锚点显式确定，无召回问题；
    预筛只能"跳过"不能"确认"，阈值偏松会静默漏报错引，而评分成本经缓存后可忽略）
  - 未启用评分模型时，显式请求评分会得到未启用提示并要求复核。普通 verify 不调用评分模型。
  - 缓存优先：citation_scores 表全命中则直接返回聚合结果，不调 API；缓存输入指纹同时包含原始引用句和摘要，摘要变化自动不命中
  - 引用关系：每份手稿事务替换 paper_refs，空引用集清空旧关系；不存在的句柄单独提示，数据库失败回滚
  - 输出阈值：lowScore 使用 scoring.low_score_threshold，lowConsensus 使用 consensus_threshold；
    最终分按模型 `weight` 加权，成功模型数 `< scoring.min_models`（默认 2）时不出分
  - 优雅降级：部分模型失败（401/超时）不影响其他模型评分
  - 失败可见：全部模型失败时该条仍保留在 `results` 中，`scoredModels` 记成功模型数、
    `failed[]` 记各模型失败原因；`lowScore`/`lowConsensus` 仅在 `scoredModels>0` 时置位
    （避免把"没评上"误报成"评分低"）。score 缺失或 null 记为模型失败，显式 0 是有效评分。解析层容忍 markdown 代码块围栏与前后说明文字
    （部分 OpenAI 兼容模型习惯返回 ```json 围栏，严格 Unmarshal 会整条丢弃）
- **能力边界（缺引用检测）**：`ExtractCiteSentences` 锚点驱动，只对**已含 `[@citeKey]` 的句子**
  生成评分项。因此 citation-refs 检不出"该有引用而无引用"，且"无引用句"不会出现在评分结果里
  （不要把它当作漏报 bug）。间接兜底见「不包含」

## 新增验收目标（待回归）

- 单章不要求其余章节。指定规则被阶段、文种或配置过滤时说明原因。列明实际规范、覆盖范围及需复核的引文。
- 核验与排版按同一引用范围处理续行、表格、附录及代码。标书 endnote 的文末条目计数和论断核对分别说明。
- `fix` 的自动改动保留定量含义、原始标识和引文归属。跨句归属不明时只提示。核对预览、备份和二次执行结果。
- 评分输入以完整引用句为准，保护小数与区间。低分、分歧和未出分供人工逐项复核。

## 测试要求

- [x] manuscript-spec.yaml 解析：默认值 / 自定义 / 非法配置报错（FR-LINT-07）
- [x] init 集成：`.litkit/` 基础设施（AGENTS.md / verifier_models.json / litkit.db）+ `.agents/skills/` +
  `<type-lang>/manuscript-spec.yaml`、--type review 生效、无 force 不覆盖
- [x] zh/en 各自违规样例全部被检出（FR-LINT-02/03 验收）
- [x] 三要素完整性测试：rule_id / problem / suggestion 全有
- [x] mode 递增范围测试：chapter/draft/final 启用规则递增
- [x] R5.2/R5.4 模式语义：`[待引证]` 在 chapter/draft 不报、final 报；`[TODO]`/`[TBD]` 在 draft 报
