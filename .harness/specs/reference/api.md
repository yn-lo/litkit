# 接口规范 — litkit

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

> 本文件定义 CLI 命令与环境变量。
> 数据模型（Paper/SearchResult/PaperSource）见 [`data-model.md`](data-model.md)。
> 错误码与 VerifyIssue 结构见 [`error-codes.md`](error-codes.md)。

## 1. CLI

### 1.1 全局约定

- 输出：默认 JSON（可读模式下人类可读）
- 全局 `--json-errors` 将命令执行错误以单行 JSON 写入 stderr，含 `exitCode`、`message` 和 `code`（`invalid_argument`、`runtime_error`、`partial_failure`、`check_failed`）。配置加载失败发生在命令解析之前，仍为文本。stdout 契约不变。
- 退出码：`0` 成功 / `1` 运行错误 / `2` 参数错误 / `3` 部分源失败但部分成功
- 所有子命令支持 `--help`；帮助信息自描述（供 AI 调用）

### 1.2 子命令

```
litkit search <query> [-s sources] [-n N] [--mode tiab|full] [--years N|--since YEAR] [-y year] [--keep-no-abstract | --allow-no-abstract] [--record PATH] [--exclude TERM,...] [--no-store] [--full]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `-s, --sources` | 逗号分隔源列表（`litkit sources` 查看） | 全部默认源（受 `.env` 白名单/排除配置影响） |
| `-n, --max-results` | 每源最大条数 | 5 |
| `--mode` | `tiab` 按源支持的题名、摘要与关键词查询，`full` 扩大检索字段。仅 pubmed、arxiv、openalex 区分两档 | `tiab`（`LITKIT_DEFAULT_SEARCH_MODE`） |
| `--years` | 最近 N 年；`0`=不限 | 3（`LITKIT_DEFAULT_RECENT_YEARS`） |
| `--since` | 显式起始年份（含），优先于 `--years` | 无 |
| `-y, --year` | 按著录年份精确过滤，优先于 `--since` 和 `--years`。限定时间范围时排除年份未知的记录 | 无 |
| `--keep-no-abstract` | 保留无摘要结果，缺摘要条目不入库 | 关 |
| `--allow-no-abstract` | 保留并允许缺摘要入库，和上一项互斥，`--no-store` 优先 | 关 |
| `--record PATH` | 新建 JSON 文件，记录时间、版本、实际查询条件、窗口、过滤、失败与结果元数据，不覆盖已有文件 | 关 |
| `--exclude` | 逗号分隔排除词：标题或摘要命中任一排除词即剔除（本地召回后筛查，先排除后入库） | 无 |
| `--no-store` | 探索模式：只检索不入库，不分配 citeKey（无需工作目录/文献库）；确认相关后去掉本选项正式检索 | 关 |
| `--full` | 输出完整元数据 + 完整错误（默认精简视图，FR-IFACE-02） | 关 |

> 远程与本地检索均仅 keyword 模式（FR-SEARCH-07）。
> 分词、引号和布尔语法因适配器而异。复杂查询应按源核对实际字段，见[平台矩阵](platform-matrix.md)。
> `errors` 默认精简为失败类型（`timeout` / `rate limited` / `HTTP <码>`），完整错误需 `--full`（FR-IFACE-02）。
> **检索词语言**：英文源（arxiv/pubmed/openalex/semantic_scholar）用英文关键词；中文文献用 `-s crossref,doaj` 配中文关键词（FR-SRC-20/21）。
> `--mode full` 不保证检索全文，也不下载论文。`--full` 只展开输出。默认近 3 年（`LITKIT_DEFAULT_RECENT_YEARS`）。
> 检索按注册表源名字典序合并，优先核对 DOI、PMID、arXiv ID。强标识符冲突时不自动合并，缺失时结合题名和首位作者判定。通常取首个非空值，优先保留非 AI 摘要和更完整的相容作者列表，再对合并结果执行排除词筛查。无摘要能力的源须指定源名并显式启用保留或入库选项。
> **探索模式**：`--no-store` 只返回结果不入库，适合拿不准检索词时试跑，避免弱相关文献污染文献库。
> **无摘要过滤下推**：默认丢弃无摘要论文时，pubmed（`hasabstract`）、openalex（`has_abstract:true`）、
> crossref（`has-abstract:true`）在服务端先过滤，避免「先按 `-n` 截断再本地过滤」导致整源为空。
> `biorxiv`、`medrxiv` 仅对近期批次做本地筛选。可显式指定 `-s` 或加入项目白名单。arXiv 默认参与。核对单篇文献的版本与发表状态。

输出：`{ total, sourceResults, filteredNoAbstract?, warnings?, errors?, papers[] }`

默认 `sourceResults` 统计各源经关键词、年份筛选和条数限制后的候选数，`--full` 展开为候选数组。它不代表平台总命中数。`total` 与 `papers` 对应合并过滤后的结果。
`filteredNoAbstract` 仅计合并后本地剔除的无摘要条目。`warnings` 按源列出查询降级和窗口限制等提示。检查 `errors` 区分请求失败与零命中。部分源失败时退出 3，即使成功的源返回零条。全部源失败时退出 1。

`--record` 可与 `--no-store` 配合。记录含 `time`（UTC）、`version`、`query`、`options`、`sources`、`failedSources`、`deduplicated`（合并消除数）、合并后过滤数 `filteredNoAbstract` 和 `filteredExcluded`、`total` 及完整 `papers`。记录保留输入的检索词，请勿在检索词中放入个人信息或凭据。

- `sources` 按源列出实际 `mode`、查询参数 `parameters`（不含配置的密钥或联系邮箱）、请求窗口 `window`、上游报告总数 `upstreamTotal`（未知为 null）、本次返回量 `returned`、达到窗口或截断标记 `limitReached`，以及可选的 `warnings` 和精简 `error`。
- 各源 `filteredKeyword`、`filteredYear`、`filteredLimit` 为本地筛选计数。源内 `filteredNoAbstract` 和 `filteredExcluded` 按合并前候选计算，跨源可能补齐摘要，不能直接相加推算最终结果。默认近 3 年、每源 5 条适合试词，综述应另行核对时间和覆盖范围。

```
litkit init --type review|empirical|qualitative|book|proposal --lang zh|en [--force] [--journal NAME] [--subtype NAME] [--study-facts] [--full]
litkit init --refresh [--force] [--dry-run]
litkit spec show [--type TYPE] [--lang zh|en]
litkit spec validate [--type TYPE] [--lang zh|en]
litkit spec diff [--type TYPE] [--lang zh|en]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `--force` | 覆盖已生成的模板文件（`.env` / `.litkit/verifier_models.json` **永不覆盖**，避免丢失本地配置与模型清单）；配合 `--refresh` 时连用户改过的技能/spec 也覆盖 | 关 |
| `--refresh` | 刷新已有项目的受管模板（`.litkit/AGENTS.md`、`.agents/skills/**`、各类型 `manuscript-spec.yaml`、根 AGENTS.md / `.gitignore` 受管区块），无需 `--type/--lang`；用户改过的文件默认跳过并标记，`.env` / `verifier_models.json` 永不覆盖 | 关 |
| `--type` | 论文类型：`review`（综述）\| `empirical`（四段式实证）\| `qualitative`（质性研究，主题呈现）\| `book`（书籍，中文编校细则）\| `proposal`（标书）；非终端模式必填 | 终端向导 |
| `--lang` | 撰写语言；非终端模式必填 | 终端向导 |
| `--study-facts` | 创建 `.litkit/study-facts.yaml`，任何刷新或强制初始化均保留已有事实表 | 关 |
| `--subtype` | 写作子类型，仅指导写作，不替换 `sections` | 空 |
| `--full` | 初始化结果额外列出 `created` 清单 | 关 |
| `--dry-run` | 配合 `--refresh` 预览更新及跳过的文件，不写入 | 关 |
| `--journal` | 目标期刊名称（写入 spec 的 `journal` 字段；当前仅留档，暂无规则读取） | 空 |

> 初始化当前工作目录：生成 `.env`（默认配置）、`.litkit/`（`AGENTS.md` + `verifier_models.json` + `litkit.db`）、
> `.agents/skills/`（litkit / academic-style / manuscript-format / citation-audit / observational-study 技能）、`.litkit/<type-lang>/manuscript-spec.yaml`，
> 规范顶部十条写作规定供起草与修订时阅读。`litkit spec show` 展示生效字段。
> 在项目根 `AGENTS.md` 注入 litkit 受管区块（`<!-- >>> litkit >>> -->` 标记，保留用户内容；`--force` 刷新区块），
> 并在 `.gitignore` 追加 litkit 受管区块（`.env`、`.litkit/`、`.agents/`、`outputs/`、`downloads/`）。
> 已存在文件默认不覆盖；`--force` 刷新模板，但 `.env` 与 `verifier_models.json` 永不覆盖。换新工作目录 → `litkit init`。
> `init` 会写 `.litkit/manifest.json` 记录模板指纹与项目文件基线。`verify` / `manuscript` / `fix` / `rules`
> 启动时若发现项目内容落后于当前二进制，仅向 stderr 提示 `litkit init --refresh`，不阻断执行。
> 非交互模式必须明确指定类型和语言。book、proposal 仅有中文模板，不支持的组合在写入前报错。根 AGENTS.md 和 .gitignore 刷新受管区块，区块外内容保留。

初始化结果包含 `initialized/workDir/paperType/lang/spec/guide/manuscriptDir/citationStyle`，有子类型或事实表时包含 `subtype/studyFacts`。手稿目录为建议位置，按需创建。刷新返回 `dryRun/updated/skipped/workDir`，普通刷新保留改过的模板。

**项目规范**。`spec show` 查看生效配置，`spec validate` 检查 YAML 字段、类型、阈值、规则、目录匹配及 CSL 可加载性，`spec diff` 给出与当前内置模板的字段差异。三者均需已有项目规范，存在多个匹配时显式选择类型和语言。无版本号按 v1 读取，旧版自定义配置可先比较后手动合并。v2 拒绝未知字段和多文档 YAML，用户备注放在 `extensions`。

- `subtype` 支持 empirical 的 cohort、case_control、cross_sectional、randomized_trial，review 的 narrative、scoping、systematic、meta_analysis，qualitative 的 phenomenology、grounded_theory、thematic_analysis。
- `abstract.draft/final` 为 optional 或 required，由 R1.5 分阶段检查。chapter 不强制摘要。`structured` 和 `writing` 只指导写作。lists、cross_references、first_person 可设 allow、discourage、prefer。
- `rule_levels` 以规则 ID 为键，支持 error、warning、off。warning 需人工复核，off 与旧版 `skip_rules` 一同作用于 verify 和 fix。JSON 的 `violations[].level` 标明实际等级。R7.2 的 `boast_preset` 选择共享词表，`boast_exempt` 按词豁免，显式 `boast_words` 列表完全替换词表。
- proposal 默认 endnote。R10.3 检查文末参考文献节与正文内联标记，R5.3 统计文末编号条目。R10.2 检查配置了 `section_limits` 的章节。
- 研究事实表可用 `statistical_results` 登记 litkit-stat 输出路径、命令、核对状态。仅作人工及写作代理核对，CLI 不执行外部统计程序。

```
litkit metadata <id_type> <identifier>
```

| 参数 | 说明 |
|---|---|
| `id_type` | `doi` \| `pmid` \| `arxiv` \| `title` |
| `identifier` | 对应标识符 / 标题 |

输出：`Paper | null`

`title` 从 Crossref 前 5 条候选中匹配完整标题（忽略大小写及空白差异）。没有唯一匹配时输出 `null`，手稿中的对应占位符列入 `unresolved`。模糊查找用 `search`，同名文献用 DOI、PMID 或 arXiv ID 区分。

反查与检索共用各源凭据及进程内限速。指定 arXiv 版本号时只接受对应版本。上游明确关联的正式版 DOI 放入预印本的 `publishedDoi`，正式版须另行核对。团体署名整体保留在作者的 `family` 中。PubMed 分节摘要保留分节信息，PubMed 与 Crossref 的常见上下标和比较符号按文本呈现。

```
litkit fetch <cite_key|doi>
```

| 参数 | 说明 |
|---|---|
| `<cite_key\|doi>` | 3–5 字母引用标识或 DOI；论文须已入库 |

输出 `{ citeKey, pdfPath?, fulltext, via, warning? }`，`via` 取 `cache`、`unpaywall` 或 `scihub`。仅在项目库、文献、路径和 PDF 内容与下载记录相符时返回缓存路径。旧库无凭证、文件已替换或同名文件无法核实时保留文件，若有缓存文本则返回文本和 `warning`，否则报错。文件缺失时仍可使用已有缓存文本。
流程：Unpaywall 按 DOI 解析 OA PDF（需 `LITKIT_UNPAYWALL_EMAIL`），按直链优先顺序最多尝试 5 个不同地址，全部失败后才考虑 Sci-Hub
兜底（默认关闭，显式设置 `LITKIT_SCI_HUB_URL` 后可用）→ PDF 落盘
`<WORK_DIR>/downloads/<citeKey>.pdf` → 抽取全文缓存入库（`papers.fulltext`）。
库中已有全文缓存时直接返回（零网络）。扫描版 PDF 无文本层，抽取返回空文本。PDF 下载对公网地址及每次重定向目标做 SSRF 校验，拒绝本机、私网和链路本地地址；仅显式配置的受信任私网地址允许访问。

```
litkit sources
```

输出：`{ sources: [{ name, searchable, hasAbstract, enabled }] }`

`enabled` 表示该源是否参与未显式 `-s` 的默认检索，受 `.env` 的
`LITKIT_SEARCH_SOURCES`（白名单）与 `LITKIT_SEARCH_EXCLUDE_SOURCES`（排除）控制；
召回能力受限的源（`biorxiv` / `medrxiv`）默认不参与，需 `-s` 显式指定。

```
litkit manuscript <draft.md> [--type TYPE] [--lang zh|en] [-s style] [--preview] [--docx] [--allow-no-abstract] [--strict] [--clusters] [--keep-references] [-o output_dir]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `--lang` | 写作语言模式 | `LITKIT_LANG` → 项目规范 → zh |
| `-s, --style` | 引用样式：`gb7714-2025` / `apa` / `ieee` / `.csl` 路径 / `WORK_DIR/styles/<name>.csl` | 项目 citation.style，缺省按 lang |
| `--preview` | 生成**校对版** md（与投稿版并存）：正文用自描述标记（`[@doi:{DOI} — 标题]`；无 DOI 用 `[@标题]`），文末附核对清单；**不经过 CSL 引擎**，仅供人工核对，不用于投稿 | 关 |
| `--allow-no-abstract` | 允许现场反查缺摘要时入库并引用，否则该占位符列入 `unresolved` | 关 |
| `--clusters` | 按位置附加 `clusters`，含 tokens、mark 和渲染正文中从零起的 UTF-8 字节区间 [start, end)。简表 `citationMap` 优先单引标记，否则给出首次合引标记 | 关 |
| `--keep-references` | 当原稿已有文末参考文献且正文需渲染引用，默认提示冲突。指定此项保留原列表，不自动追加，编号和对应关系须人工核对 | 关 |
| `--strict` | 仍有未解析引用时输出 JSON 和空 `files`，退出 1，不写产物 | 关 |
| `--docx` | 生成 Word（需 Pandoc；内置纯黑全网格表格模板，禁用语法高亮） | 关 |
| `-o, --output-dir` | 输出目录（默认 WORK_DIR/outputs） | WORK_DIR/outputs |

产物：`{base}_{ts}.md`（正文 + 文末参考文献列表）+ `{base}_{ts}.bib` + `{base}_{ts}.ris` + `{base}_{ts}.restore.json`（草稿还原映射）+（可选）`{base}_{ts}.docx`；`--preview` 时额外产出 `{base}_{ts}.preview.md`。`ts` 为时间戳（精确到毫秒，统一格式 `20060102_150405_000`），`base` 为输入文件名去除扩展名。所有产物共用一个时间戳。若同名批次已存在，依次顺延毫秒。

正文、段落续行、表格及附录的引用均参与核验、索引与排版。参考文献节止于下一处同级或更高级标题。YAML 头、代码块、行内代码及转义示例 `\[@AAA]` 保持原样。裸键支持 `[@AAA]`、`[@AAA,BBB]` 和同一行相邻引用。CSL 可将多个引用合并成一簇。反查标识符中的逗号保留原义，同一标记只反查一次，按入库合并后的记录统一著录。

`unresolved` 保留去重列表。`unresolvedDetails` 逐处给出 `token`、`line` 和 `column`（原稿行、字符列均从 1 起算）及 `reason`。原因包括未闭合 `unclosed`、结构损坏 `malformed`、本地未命中 `not_found`、无法反查 `not_resolved`、反查未命中或歧义 `not_found_or_ambiguous`、缺摘要 `no_abstract`、身份冲突 `identity_conflict`。命中题名或保留已有文献表时，阅读 `warnings` 提示并人工复核。交换文件中省略的摘要见下文 `omittedAbstracts`。

```
litkit restore <formatted.md> [--map PATH] [-o PATH]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `--map` | 还原映射路径（由 `litkit manuscript` 同批生成） | 与投稿版同名 `.restore.json` |
| `-o, --output` | 草稿输出路径（已存在时拒绝覆盖） | `<输入名>.draft.md` |

> 用投稿版同批的 `.restore.json` 把渲染后的 `[1]` / `(Author, Year)` 原位换回 `[@citeKey]` 等原始占位符，仅去除本次自动追加的参考文献，逐字节还原草稿。保留的原有文献表和附录也会还原。
> 映射按投稿版 SHA256 锚定：`formatted.md` 被改动过则拒绝还原。旧版本生成、缺少映射文件的投稿版无法精确还原，需用草稿重新生成。输出 JSON：`{draft, map, citations}`。

```
litkit styles list
litkit styles show <name>
litkit styles export <name> [-o dir]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `list` | 列出内置样式与 `WORK_DIR/styles/*.csl`；同名冲突会标记 `conflict` | — |
| `show` | 输出指定样式的原始 CSL（JSON：`{name, builtin, content}`） | — |
| `export` | 将内置样式导出为 `<name>-custom.csl`（内置名保留，不覆盖） | `WORK_DIR/styles` |

> 内置样式：`gb7714-2025`、`apa`、`ieee`。用户样式放入 `WORK_DIR/styles/`，以文件名 stem 引用（如 `journal-x.csl` → `--style journal-x`）。
> 内置 APA 为精简样式，覆盖常见文献著录。期刊有特殊稿约时用 `-s` 指定相应的完整 CSL 并核对成稿。
> 内置名保留：用户目录中的同名文件不会覆盖内置样式，只在 `styles list` 中标记冲突。

```
litkit export [papers.json | -] [--keys K1,K2 | --all] [--strict] [-f bibtex|ris|text] [-s style] [--type TYPE] [--lang zh|en]
litkit lib add <metadata.json | -> [--doi <DOI> | --pmid <PMID> | --arxiv <ID>] [--allow-no-abstract | --require-abstract] [--replace-metadata]
litkit lib get <cite_key> [cite_key ...]
litkit lib list [--source S] [--sort year|id] [--limit N] [--offset N] [--full]
litkit lib search <keyword> [--limit N] [--offset N] [--full]
litkit lib rm <cite_key>          # 别名：forget
litkit lib stats | path
```

```
litkit export [papers.json | -] [--keys K1,K2 | --all] [--strict] [-f bibtex|ris|text] [-s style] [--type TYPE] [--lang zh|en]
```

> 数据源三选一：`<papers.json>`（数组或 `{"papers":[...]}`；`-` 读 stdin）、
> `--keys`（从本地库按 citeKey 取）、`--all`（导出全库）。
> 精简 JSON 根据 citeKey 回查本地库并核对题名、第一作者、年份、摘要与期刊。提供文献类型、DOI、关联正式版 DOI 或摘要来源时也会核对。无法确认匹配时须提供原项目 `--full` 输出。`--keys` 遇缺失返回 `missing`，加 `--strict` 则退出 1，内容为空。
> JSON 输入中同键记录仅在内容一致时合并，冲突退出 2。跨项目先核对完整元数据，再分配唯一键或移除短键。无键同题记录分别保留。`count` 对应生成的实际条数。若 CSL 生成的书目条数与登记数不同，则报错并中止。
> `export` 和 `manuscript` 的 BibTeX、RIS 仅将标为 `original` 或已知学术源提供的摘要写入标准摘要字段。省略的概述与来源不明的摘要列在 `omittedAbstracts` 中，含 `index`（从 1 起的交换文件条目序号）、可选 `citeKey` 和 `source`（`ai`、`manual` 或 `unknown`）。没有摘要的记录不列入该字段，书目照常导出。
> `text` 格式与 manuscript 均优先使用 `-s`，其次取 `--type/--lang` 匹配的项目 `citation.style`（相对路径基于工作目录）。无规范时文本导出默认 APA。输出：`{ format, count, content }`。

```
litkit lib add <metadata.json | -> [--doi <DOI> | --pmid <PMID> | --arxiv <ID>] [--allow-no-abstract | --require-abstract] [--replace-metadata]
```

> 录入文献元数据，两种模式二选一。
> **模式 1：`<metadata.json | ->` 手动录入**（单对象或对象数组；`-` 从 stdin 读，免临时文件；AI 手动添加检索源覆盖不到的文献）。
> `title` 必填，`abstract` 默认必填。数组先整体校验，再以单个事务入库。
> `abstractSource` 可标记 `original`（原始摘要）、`manual`（人工整理，默认）、`ai`（AI 生成），请按实际来源填写。
> **可选**：`authors`（字符串数组 `["张三"]` 或对象数组 `[{"family","given"}]`）、
> `year`、`venue`、`doi`、`pmid`、`arxivId`、`publishedDoi`（预印本关联的正式版 DOI，不得与当前论文的 `doi` 相同）、`url`、`docType`、`volume`、`number`、`pages`、`publisher`、`city`、`institution`、`accessDate`（网页 [EB/OL] 访问日期）。
> **模式 2：`--doi` / `--pmid` / `--arxiv` 反查入库**（CrossRef / PubMed efetch / arXiv；三者互斥）。
> DOI 反查缺摘要时尝试从 OpenAlex 补齐，须 DOI 一致、类型已知且版本相容。PMID 走 efetch（含摘要与卷期页）。
> 两种模式默认都要求摘要（`--require-abstract`），缺失时退出 2。可显式使用 `--allow-no-abstract` 或 `--require-abstract=false` 放宽。
> `lib get` 和完整元数据中可用 `abstractSource`、`authorsSource`、`yearSource` 核对字段来源。旧数据来源不明时省略。上游提供预印本正式版 DOI 时输出 `publishedDoi`，保留两个版本的独立身份。
> 同一 DOI（无 DOI 时优先核对 PMID 和 arXiv ID，最后按题名与第一作者签名或源 ID 回退）重复录入时更新字段、保留原 citeKey（`inserted=false`）。
> 默认禁止用人工概述或 AI 摘要覆盖原摘要，保留较长作者列表，手动导入时用 `preserved` 列出已拦截的降级字段。手动导入 JSON 可加 `--replace-metadata` 显式允许人工概述、AI 摘要和较短作者列表覆盖。标识符冲突仍须核对。
> 缺失字段保留已有值。先核对 DOI、PMID、arXiv ID 及版本。同题缺共同标识时还需摘要或作者、出版年与载体等证据相符。证据不足保留独立记录，多候选或强标识与版本冲突时拒绝更新。同一文献补全 DOI 沿用原键。
> 手动录入 `source=manual`；DOI 反查 `source=crossref`，可用 `lib list --source` / `lib stats` 区分。
> 输出：`{ added, papers: [{ citeKey, title, inserted }] }`（`--doi` 单条为 `{ citeKey, title, inserted }`）。

```
litkit lib get <cite_key> [cite_key ...]
```

> `lib search` 支持题名、作者、摘要子串及 DOI、PMID、arXiv ID 精确匹配，可用 DOI 解析器 URL 或 `PMID:`、`arXiv:` 前缀。
>
> `lib get` 按一个或多个 3 至 5 字母 citeKey 查询库内文献条目（大小写不敏感），返回**完整元数据（含摘要）**（AI 取引用详情用，FR-LIB）。
> 未命中的键放入 `missing` 字段，命中的按输入顺序去重后放 `papers`。
> 输出：`{ papers: [ Paper... ], missing: [ citeKey... ] }`。

```
litkit lib rm <cite_key>
```

> 删除条目、引用标记和关联缓存。删除前在 stderr 提示已有索引的引用数量。删除后短键停用。仅清理本项目下载且路径、内容和文献身份均核实的 PDF。
> 输出：`{ citeKey, removed, pdfRemoved }`（`pdfRemoved=false` 表示文件缺失、无法确认归属或清理失败，后两种情况在 stderr 提示）。

```
litkit lint init [project_dir] [--force] [--lang zh|en] [--type review|empirical|qualitative|book|proposal] [--journal NAME]
litkit rules
```

```
litkit rules
```

输出：`{ rules: [{ id, name, category, langs, types, method, from, fixable }] }`

| 字段 | 含义 |
|---|---|
| `id` | 规则 ID（如 `R3.4`，用于 `--skip` 与 spec `skip_rules`） |
| `category` | 检查类别（`--check`/`--skip-check` 用） |
| `types` | 适用论文类型（空=`[]` 表示全部类型） |
| `from` | 启用模式：`chapter` \| `draft` \| `final`（递增） |

> 纯查询命令，不依赖工作目录/文献库。

```
litkit fix <file.md> [file2.md ...] [--lang zh|en] [--type review|empirical|qualitative|book|proposal] [--rule R3.1,R3.2] [--skip R2.1] [--dry-run] [--backup]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `<file.md> ...` | 待修正 Markdown 文件（支持多文件，原地覆盖） | 必填 |
| `--lang` / `--type` | 写作语言与论文类型，规范选择与 verify 相同 | 自动匹配 |
| `--dry-run` | 预览修正计数、行号和逐行修改前后内容，不写稿件或备份 | 关 |
| `--backup` | 改动前复制原始字节至同目录 `<文件名>.bak`，备份存在则停止该文件写入 | 关 |
| `--rule` | 仅修正指定规则（逗号分隔） | 全部可修规则 |
| `--skip` | 跳过指定规则（逗号分隔） | 无 |

> spec 的 `skip_rules` 与 verify 一致：永久跳过对应规则（等效每次携带 `--skip`）。
> 可修规则同样按 spec 的 `lang`/`paper_type` 过滤：zh 专属规则（R3.1/R3.2/R3.3/R3.5/R3.6）
> 不会作用于 en 规范；R2.1 仅作用于 empirical。
> 文件行尾风格原样保留（CRLF 文件修复后仍为 CRLF）。

> 仅修正"字符级确定性"规则：全半角（R3.1）、直引号（R3.2）、数字范围（R3.3，仅两端单位大小写完全相同的范围合并）、中文括号（R3.5）、中文省略号（R3.6）、P 值格式（R2.1，大于类比较 P>0.0001 保留原语义不折叠为 P<0.001）、
> 加粗标记（R1.4）、标题冒号（R7.1）、标题末尾标点（R1.2）、引用位置（R6.1）。
> 保留 YAML 头部、表格、参考文献节、反引号/波浪号代码围栏、缩进代码块、行内代码（含跨行跨度）、URL、链接目标、引用式链接定义和 HTML 标签；仅修正这些区域之外的正文。
> 语义/结构类规则不可自动修（`litkit rules` 可查全部规则，`fixable=true` 才可修）。
> 保护引用标记、DOI、PMID 和 arXiv 标识，标题中的时间与比例保留冒号。R6.1 仅自动移动段末句号后的引用组，归属不明时保留原位并列入 `review`。
> 输出 `{spec, lang, paperType, dryRun, files: {"<path>": {applied, changes, review}}}`。`applied` 按规则统计修正行数，预览时 `changes` 列出 `{line, before, after}`。没有改动和待复核项的文件省略。

```
litkit verify <file.md> [file2.md ...] [--lang zh|en] [--mode chapter|draft|final] [--type review|empirical|qualitative|book|proposal] [--rule R2.1,R7.1] [--skip R4.2] [--check CAT] [--skip-check CAT] [--aggregate] [--report json|citation-refs] [--md PATH] [--no-md] [--strict]
```

| 参数 | 说明 | 默认 |
|---|---|---|
| `<file.md> ...` | 待验证 Markdown 文件（支持多文件） | 必填 |
| `--lang` | 写作语言模式 | `LITKIT_LANG` → 项目规范 → zh |
| `--mode` | 验证深度：`chapter`（结构+章节字数）\| `draft`（+数据/标点/引用）\| `final`（+字数/行文） | draft |
| `--type` | 论文类型：`review` \| `empirical` \| `qualitative` \| `book` \| `proposal`（空=从 spec 自动取） | 空 |
| `--rule` | 仅运行指定规则（逗号分隔，如 `R2.1,R7.1`） | 全部 |
| `--skip` | 跳过指定规则（逗号分隔，未知 ID 报错） | 无 |
| `--check` / `--skip-check` | 仅运行/跳过指定检查类别（逗号分隔） | 无 |
| `--aggregate` | 按参数顺序合并同一稿件各章，统一核验结构、摘要、总字数与引用总数，行号映射回各文件。默认分别核验独立稿件 | 关 |
| `--report` | `json`（默认）\| `citation-refs`（附加 LLM 引用评分）；其他值报参数错误 | json |
| `--md` | 人类可读 Markdown 报告输出路径（覆盖写，不能与任一输入文稿指向同一文件，相对路径按当前工作目录） | `<WORK_DIR>/outputs/verify-report.md` |
| `--strict` | 需人工复核或撤稿检查存在跳过项时也返回 1 | 关 |
| `--no-md` | 不生成人类可读报告（与 `--md` 同时给出时以 `--no-md` 为准） | 关 |

> `verify` 和 `fix` 在工作目录下匹配 `.litkit/<type-lang>/manuscript-spec.yaml`。已有项目规范或初始化清单时必须唯一匹配，缺失或多份匹配均报参数错误。独立文稿使用匹配的内置预设，默认 empirical/zh。无可用预设或规范无效时返回错误。
> 查库类附加检查（R5.6 引用存在 / R5.7 撤稿 / R5.8 时效 / R5.9 自引）已纳入规则列表，归属 citation 类别，draft 起启用；同样遵循 `--rule`/`--skip` 和 `--check`/`--skip-check` 筛选：局部验证（如 `--rule R3.1` 或 `--check punctuation`）不会被缺失引用阻断。
> 规则的默认检查方式见 `litkit rules`。最终判定以命中项的 `level` 为准。
> spec 的 `skip_rules` 字段可永久跳过指定规则（等效每次 `--skip`）。
> 模式递增：chapter → draft → final，高模式包含低模式全部规则。
> R5.2（`[待引证]` 占位符）仅在 final 模式判违规：chapter/draft 阶段为"证据不足待补文献"的合法中间态；
> R5.4（`[TODO]`/`[TBD]` 待办标记）draft 起即违规。
> `chapter` 允许独立章节从中间编号开始。全文章节完整性 R1.5 从 `draft` 启用。表格参与引用与占位符检查，代码及参考文献区不作正文检查。
> `scope` 记录实际使用的规范路径或 `builtin`、模式、是否合并及已执行的 `rules`。非 final 或有筛选、禁用规则时 `partial=true`。指定或禁用的规则未运行时查看 `skipped`。零规则执行需人工复核。
> `endnote` 模式下 R10.3 检查文末编号、空条目和重复条目。`endnotes` 按 `{file,line}` 列出需人工核对文献身份、撤稿状态及论断对应关系的条目。

输出：

```json
{
  "scope": {
    "mode": "draft", "lang": "zh", "paperType": "empirical", "spec": "builtin",
    "aggregate": false, "partial": true, "rules": ["R2.1", "R3.1"],
    "skipped": {"R5.2": "从 final 模式启用"}
  },
  "files": [
    {
      "path": "chapter1.md",
      "violations": [
        { "ruleId": "R3.1", "line": 42, "problem": "...", "suggestion": "...", "fixable": true },
        { "ruleId": "R2.1", "line": 55, "problem": "...", "suggestion": "...", "fixable": true }
      ]
    }
  ],
  "passed": false,
  "exitHint": "fix_and_rerun",
  "fixHint": "2 处可自动修正，先预览修改 litkit fix --lang zh --type empirical --dry-run chapter1.md",
  "manualChecklist": ["数据一致性：核对正文数据与表格/图片是否一致", "术语缩写：核对缩写首次出现是否给出全称"],
  "reportPath": "outputs/verify-report.md"
}
```

`fixable`（violation 级）：该违规可由 `litkit fix` 自动修正（字符级确定性替换）。
`fixHint` 仅在存在可修项时给出预览命令。核对改动后按需加 `--backup` 写回，再重跑 verify。
`reportPath`（报告级）：本次自动生成的人类可读 Markdown 报告路径（默认覆盖写
`<WORK_DIR>/outputs/verify-report.md`，含正文字数/摘要字数/章节字数、按类别分组的违规明细、
引用时效与人工核对清单）；`--no-md` 或写盘失败时省略。报告只做事实呈现，判定以本 JSON 为准。

R5.6 启用或明确请求评分时，按文件重建本地引用索引，含表格引用。清空引用时删除旧关系。仅显式请求评分且启用模型时会向模型发送引用句和摘要。空占位符及空成员在 R5.1 下报错，严格排版也拒绝输出。

`pendingIdentifiers` 为尚需反查的去重占位符数。启用相关引用检查时，这些占位符要求人工复核，R5.7 将其计入 `skipped`。撤稿接口未命中或 DOI 不符计入 `unknown`。
`citationRefs` 启用评分后报告 `total`、`scored`、`skipped`、`unconfirmed`，按引用句和 citeKey 组合计数。无摘要和 AI 摘要不评分，`skippedAI` 为其中 AI 摘要数量。成功模型数不足时 `insufficient=true`，不使用该项分数。请求评分但未启用、覆盖不足、低分（`lowScore`）或模型分歧大（`lowConsensus`）时均需人工复核。按 `results` 中的文件、行号、引用句和 citeKey 核对原文。

`recency`（R5.8 引用时效两档统计，S 类提示，`total>0` 且已解析出年份时才输出）：
- `total`：已解析出年份的被引文献总数（按文献身份去重）
- `within5`：距今 ≤ `warn_age_years`（默认 5）篇数
- `over5`：距今 > `warn_age_years`（默认 5）篇数（含 `over10`）
- `over10`：距今 > `max_age_years`（默认 10）篇数
- `recentRatio`：`within5 / total`（近 5 年文献占比）
- `note`：仅 `over5>0` 时输出，说明时效"仅报告，非建议替换"（经典或奠基性文献可按需保留）

违规：距今 > `max_age_years`（默认 10）的逐篇报 R5.8；距今介于 `warn_age_years` 与 `max_age_years` 之间的按篇数聚合提示一条 R5.8（附近 5 年占比）。两者均属 S 类，默认提示复核，严格模式下需复核也会退出 1。

R5.9 的自引比例按可查到的不同文献计算，要求完整姓名匹配，同姓不足以认定自引。

| exitHint | 含义 |
|---|---|
| `pass` | 在本次选定范围内未报告需处理的问题。确认规则在所选模式下适用，另核对证据支持程度 |
| `fix_and_rerun` | 有 error 级违规，修复后重跑 |
| `manual_review` | 有 warning 或具体待核事项。通用人工清单本身不会触发此结论 |

退出码：`0` = 通过或仅需人工复核；`1` = 有 error 级违规需修复，或 `--strict` 下需人工复核。

## 2. 环境变量

| 变量 | 必需 | 作用 |
|---|---|---|
| LITKIT_SEMANTIC_SCHOLAR_API_KEY | 可选 | Semantic Scholar 速率提升 |
| LITKIT_PUBMED_API_KEY | 可选 | PubMed 检索与反查，进程内每秒最多 2 次请求，配置后提升到 8 次 |
| LITKIT_OPENALEX_API_KEY | 可选 | OpenAlex 检索与反查补摘要使用的 API key |
| LITKIT_CONTACT_EMAIL | 可选 | 检索与反查时发给 PubMed（email）、Crossref 和 OpenAlex（mailto）的联系邮箱，独立于 Unpaywall |
| LITKIT_IEEE_API_KEY | 二期激活 IEEE 必需 | 启用 IEEE 源 |
| LITKIT_ACM_API_KEY | 二期激活 ACM 必需 | 启用 ACM 源 |
| LITKIT_WORK_DIR | 可选 | 统一工作目录（库/输出默认在此），**默认当前目录**；不向父级继承。测试固化目录：`e:\Codes\litkit\workspace` |
| LITKIT_ENV_FILE | 可选 | 显式 .env 路径 |
| LITKIT_LANG | 可选 | 默认写作语言模式（zh/en），作为 init / lint init / manuscript / verify 的 `--lang` 默认值 |
| LITKIT_UNPAYWALL_EMAIL | 可选 | 全文 OA 解析必需（fetch，FR-FETCH-02） |
| LITKIT_SCI_HUB_URL | 可选 | Sci-Hub 兜底镜像（默认关闭，FR-FETCH-03） |
| LITKIT_FETCH_DOWNLOAD_DIR | 可选 | 全文 PDF 落盘目录（默认 <WORK_DIR>/downloads；`.env` 中的相对路径锚定该 `.env` 目录） |
| LITKIT_HTTP_TIMEOUT_MS | 可选 | 单请求超时（默认 15000） |
| LITKIT_HTTP_RETRIES | 可选 | 无请求体 GET 遇 429/503 或暂时性网络故障时的重试次数（默认各 2 次，受时间预算限制） |
| LITKIT_DEFAULT_MAX_RESULTS | 可选 | 每源默认检索条数（默认 5） |
| LITKIT_DEFAULT_RECENT_YEARS | 可选 | 默认检索时间范围（最近 N 年，默认 3；0=不限） |
| LITKIT_DEFAULT_SEARCH_MODE | 可选 | 默认检索等级（tiab / full，默认 tiab） |
| LITKIT_SEARCH_TIMEOUT_MS | 可选 | 整体检索超时（默认 60000） |
| LITKIT_SEARCH_SOURCES | 可选 | 默认检索源白名单（逗号分隔，空时使用默认启用源），显式 `-s` 时覆盖 |
| LITKIT_SEARCH_EXCLUDE_SOURCES | 可选 | 默认排除源（逗号分隔）；仅作用于未显式 `-s` 的检索 |
| LITKIT_PROXY_URL | 可选 | 显式代理支持 http、https、socks5 和 socks5h。无效时关闭外呼并保留本地功能。未配置时遵循系统代理环境变量 |
| LITKIT_LLM_API_KEY | 引用评分必需（FR-LINT-08） | LLM 评分的全局 API key（回落值）。仅接受环境变量注入；`.litkit/verifier_models.json` 禁止明文 api_key |
| LITKIT_LLM_BASE_URL | 可选 | 全局 LLM API base URL（回落值；JSON 每模型 base_url 优先） |
| LITKIT_LLM_API_KEY_<模型ID> | 可选 | 按模型 env key；命名约定：模型 id 大写、非字母数字转下划线（如 deepseek-chat → LITKIT_LLM_API_KEY_DEEPSEEK_CHAT）；优先级：按模型 env > 全局 env |
| LITKIT_LLM_BASE_URL_<模型ID> | 可选 | 按模型 env 回落 base URL（JSON base_url 优先） |
| LITKIT_LLM_TIMEOUT_MS | 可选 | LLM 单次评分超时（默认 30000） |

> 配置校验：非法枚举（`LITKIT_LANG` / `LITKIT_DEFAULT_SEARCH_MODE`）回落默认值；
> 非正的条数/超时（`DEFAULT_MAX_RESULTS` / `DEFAULT_RECENT_YEARS` 为负 / `SEARCH_TIMEOUT_MS` / `LLM_TIMEOUT_MS`）
> 统一钳制到默认值，避免单个笔误让命令在运行期以误导性参数错误失败。

### .env 发现顺序

`LITKIT_ENV_FILE` 指定 > `WORK_DIR/.env` > 当前目录 `.env` > 项目根 `.env`

仅加载项目级 `.env`，不读取全局配置；进程环境变量优先于 `.env`。
`.env` 只在当前目录查找（`LITKIT_ENV_FILE` / `LITKIT_WORK_DIR/.env` 显式优先），**不向父级溯源**。`.env` 中的相对 `LITKIT_WORK_DIR` / `LITKIT_FETCH_DOWNLOAD_DIR` 锚定到该 `.env` 所在目录；进程环境变量中的相对值按 cwd 解析。

## 3. 数据交换格式

### Paper

```json
{
  "id": "sha256:...",
  "title": "Graph Neural Networks: A Review",
  "authors": [ { "given": "Zhou", "family": "Jie" } ],
  "abstract": "...",
  "year": 2020,
  "venue": "IEEE TPAMI",
  "doi": "10.1109/TPAMI.2020.2971442",
  "pmid": null,
  "arxivId": null,
  "url": "https://doi.org/10.1109/TPAMI.2020.2971442",
  "source": "crossref",
  "docType": "article"
}
```

### SearchResult

```json
{
  "total": 23,
  "sourceResults": { "crossref": [ ... ] },
  "errors": [ { "source": "pubmed", "error": "timeout" } ],
  "papers": [ ... ]
}
```

### VerifyIssue（三要素）

详见 [`error-codes.md`](error-codes.md)。
