# litkit

面向护理与临床医学科研写作场景的论文工具包：跨源检索、规范引用、手稿排版与 AI 撰写合规门禁。

[English](README.en.md) | **中文**

## 概览

litkit 是一个 Go 编写的论文工具包（Go 1.26 / cobra / SQLite），**面向护理与临床医学科研工作**——覆盖论文从选题检索、文献管理到数据统计与撰写的全流程，医学生同样适用；聚焦临床/人群研究写作，不面向生化等基础实验学科。CLI 为唯一接口，面向 AI agent 与命令行用户：

- **跨源检索**默认并发查询 arXiv、PubMed、Semantic Scholar、OpenAlex、Crossref 和 DOAJ，合并重复结果。中文文献可用 `-s crossref,doaj`。
- **文献入库**：按 DOI / PMID / arXiv / 标题反查元数据；`lib add --doi` 反查即入库；本地 SQLite 文献库管理。
- **全文获取**：按 citeKey / DOI 取回——Unpaywall OA 优先 → 可选 Sci-Hub 兜底；PDF 落盘并缓存全文。仅复用或清理本库下载且内容、路径与文献相符的文件。
- **规范引用**：CSL 渲染（citeproc-js 内嵌），内置 GB/T 7714—2025 / APA / IEEE，支持自定义 `.csl`；导出 BibTeX / RIS / 文本。
- **手稿排版**：解析 `[@citeKey]` 占位符并按 CSL 样式生成引用；`--preview` 输出独立调试/草稿视图，`--docx` 转 Word。
- **撰写合规门禁**：机械化规则验证（语言 / 结构 / 统计 / 标点 / 引用 / 行文 / 字数），`verify` 三档模式；`fix` 自动修正可修项。

**AI-first**：默认返回 AI 写作所需最小字段集（citeKey / title / firstAuthor / year / abstract），完整元数据按需取回；CLI 输出 JSON 可被 AI shell 直接调用。

## 功能

| 能力         | 说明                                                                                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------------- |
| 跨源检索     | 6 个默认源，2 个可选源，`-s` 源过滤 / `-n` 每源条数 / `--mode tiab\|full` / `--years N` / `--since YEAR` / `-y YEAR` / `--exclude` |
| 源清单       | `sources` 列出已注册检索源及其限速配置                                                                             |
| 元数据反查   | `metadata doi\|pmid\|arxiv\|title <id>` 反查元数据（查询）；`lib add --doi <DOI>` 反查并入库                       |
| 全文获取     | `fetch <citeKey\|doi>`：Unpaywall OA → 可选 Sci-Hub 兜底；PDF 落盘 + 全文缓存（再次取回零网络）                          |
| 规范引用     | `export <papers.json> -f bibtex\|ris\|text`；CSL 样式 GB/T 7714—2025 / APA / IEEE / 自定义 `.csl` |
| 手稿排版     | `manuscript <draft.md> [-s 样式]`：`[@citeKey]` → `[1]`/`(Author, Year)`；`--preview` / `--docx` / `-o` |
| 样式管理     | `styles list\|show\|export`；用户样式放 `WORK_DIR/styles/*.csl`                                             |
| 撰写合规门禁 | `lint init` 生成约束设施；`verify --mode chapter\|draft\|final`（lang × type × mode 三维过滤）；`--report citation-refs` 引用相关性 LLM 评分；`fix` 自动修正可修项 |
| 规则查询     | `rules` 列出全部规则（ID / 类别 / 适用语言与论文类型 / 验证方法 A·S·M）                                            |
| 文献库管理   | `lib add\|get\|list\|search\|rm\|stats\|path`                                                                      |

## 默认行为和可选项

- 默认检索和入库要求摘要。`search --keep-no-abstract` 可查看缺摘要结果，缺摘要条目不入库。`search`、`lib add`、`manuscript` 均可用 `--allow-no-abstract` 显式允许缺摘要入库。只在 `fetch` 时取全文。
- 手动录入的 `abstractSource` 可为 `original`（原摘要）、`manual`（人工整理，默认）或 `ai`（AI 生成）。无摘要或标为 `ai` 的文献跳过引用评分。`lib get` 可核对来源和上游提供的正式版 DOI。
- `search --record query.json` 在新文件中保存各源实际检索条件、窗口、过滤数、失败原因及结果。可配合 `--no-store`。检查 `warnings` 和 `errors`，部分源失败时退出 3，全部失败时退出 1。
- `verify --strict` 将人工复核也视为未通过。`manuscript --strict` 遇到未解析引用时不写排版产物。两种情况均返回退出码 1。可用全局 `--json-errors` 获取结构化命令错误。
- `verify` 与 `fix` 必须唯一匹配项目规范，独立文稿可用内置预设。单章用 `--mode chapter`，同稿多章按顺序用 `litkit verify manuscript/*.md --aggregate --mode final --strict`。查看 `scope.rules` 和 `scope.skipped`，零规则、文末待核条目、评分低或模型分歧大时需人工复核。
- 用 `litkit fix draft.md --dry-run` 对照逐行修改。归属不明的引用保留原位，见 `review`。确认后用 `--backup` 备份并写回，已有 `.bak` 会阻止覆盖。
- `manuscript --clusters` 列出逐处引用。按 `unresolvedDetails` 的原稿行列修复损坏或未解析的标记。用 `--keep-references` 保留已有列表时，人工核对编号和附录引文。
- `export --keys Aaa,Bbb --strict` 防止部分导出。跨项目传完整元数据，先消除短键冲突。BibTeX 和 RIS 省略人工概述、AI 摘要和来源不明的摘要，详见 `omittedAbstracts`。

## 检索源

不依赖单一检索源，按角色组合公开开放源：

- **元数据骨干**：OpenAlex、Semantic Scholar、Crossref（反查、补全；亦作中文检索源）
- **中文语料**：Crossref、DOAJ（中文关键词可命中中文标题/中文摘要）
- **学科源**：arxiv（预印本）、PubMed（生物医学）、bioRxiv / medRxiv（生命科学预印本）
- **全文通道**：Unpaywall（OA 解析，需邮箱）→ Sci-Hub（兜底，合规风险自知）

默认近 3 年、每源 5 条适合试词。各源可缺摘要或限流。用 `-s biorxiv,medrxiv` 仅筛近期批次。预印本的 `publishedDoi` 指向上游明确关联的正式版，引用前请另行核对。Sci-Hub 默认关闭，启用前请评估合规风险。

## 环境变量

全部配置经当前目录的 `.env` 读取（`LITKIT_ENV_FILE` 可显式指定路径；发现顺序 `LITKIT_ENV_FILE` > `LITKIT_WORK_DIR/.env` > 当前目录 `.env`，进程环境变量优先，**不向父级目录溯源**），**无任何必需密钥**。litkit 不读取全局 `.env`，每个项目通过 `litkit init` 生成并维护自己的 `.env`：

| 变量                                                 | 说明                                                    |
| ---------------------------------------------------- | ------------------------------------------------------- |
| `LITKIT_WORK_DIR`                                  | 工作目录（默认当前目录；不向父级继承）                  |
| `LITKIT_ENV_FILE`                                  | 可选，显式指定 `.env` 路径                              |
| `LITKIT_LANG`                                      | 默认写作语言（zh / en，未设置时优先推断项目规范）                        |
| `LITKIT_HTTP_TIMEOUT_MS` / `LITKIT_HTTP_RETRIES` | 可选，单请求超时（默认 15000ms）/ 无请求体 GET 遇 429、503 或暂时性网络故障时的重试次数（默认各 2 次） |
| `LITKIT_PROXY_URL`                                 | 可选，显式代理（http/https/socks5）；全部外呼统一走代理。配置无效时停用外呼，本地命令仍可用 |
| `LITKIT_SEMANTIC_SCHOLAR_API_KEY` | 可选，Semantic Scholar 检索凭据 |
| `LITKIT_PUBMED_API_KEY` / `LITKIT_OPENALEX_API_KEY` | 可选，PubMed 和 OpenAlex 检索与反查凭据 |
| `LITKIT_CONTACT_EMAIL` | 可选，检索和反查时发给 PubMed、Crossref 和 OpenAlex 的联系邮箱 |
| `LITKIT_DEFAULT_MAX_RESULTS` / `LITKIT_DEFAULT_RECENT_YEARS` / `LITKIT_DEFAULT_SEARCH_MODE` / `LITKIT_SEARCH_TIMEOUT_MS` | 可选，检索默认值：每源条数（5）/ 最近年数（3）/ 检索等级（tiab）/ 检索超时 |
| `LITKIT_SEARCH_SOURCES` / `LITKIT_SEARCH_EXCLUDE_SOURCES` | 可选，默认检索源白名单 / 排除源（逗号分隔；显式 `-s` 时覆盖，未知源告警后忽略） |
| `LITKIT_UNPAYWALL_EMAIL`                           | 可选，Unpaywall 合规邮箱（不设则跳过 OA 通道）          |
| `LITKIT_SCI_HUB_URL` / `LITKIT_FETCH_DOWNLOAD_DIR` | 可选，Sci-Hub 镜像（默认关闭，显式配置后启用）/ PDF 落盘目录（默认 `WORK_DIR/downloads`；`.env` 中的相对路径锚定该 `.env` 目录） |
| `LITKIT_LLM_API_KEY` / `LITKIT_LLM_BASE_URL` / `LITKIT_LLM_TIMEOUT_MS` | 可选，LLM 引用评分凭据、endpoint 与单次超时（默认 30000ms）。API key 仅通过环境变量注入，禁止在 `.litkit/verifier_models.json` 配置明文 `api_key`；支持 `LITKIT_LLM_API_KEY_<模型ID大写>` 按模型命名约定覆盖全局值 |

完整清单与逐项注释见 [`app/.env.example`](app/.env.example)。

## 安装

### Windows（安装版，推荐）

从 [Releases](https://github.com/yn-lo/litkit/releases) 下载 `litkit-<版本>-windows-amd64-setup.exe`（ARM64 机器选 `arm64`），双击安装：

- 安装到当前用户目录 `%LocalAppData%\Programs\litkit`，无需管理员权限；
- 自动加入当前用户 `PATH`，任意目录可直接执行 `litkit`；
- 配置随项目：在项目目录执行 `litkit init` 生成项目级 `.env`（API key、代理等只作用于该项目；不创建全局配置），并在 `.gitignore` 追加受管忽略区块（`.env`、`.litkit/`、`.agents/`、`outputs/`、`downloads/`）；
- **升级**：下载新版本安装包覆盖安装即可，文献库与配置不受影响；项目模板落后时 `verify` / `manuscript` / `fix` / `rules` 会在 stderr 提示，运行 `litkit init --refresh` 刷新（用户改过的技能/spec 默认跳过，`.env` 与 `verifier_models.json` 永不覆盖）；
- **卸载**：自动移除 `PATH` 条目，不删除项目内已有的 `.env` 与文献库。

安装后新开终端执行 `litkit --version` 验证。若项目目录里还留着旧的 `litkit.exe`，Windows 会优先执行当前目录中的文件——请删除旧副本，`where litkit` 应只剩安装目录一条。

> 从 v1.1.0 及更早版本升级：旧版 `%AppData%\litkit\.env` 不再读取，请在项目目录重新执行 `litkit init`。`litkit init` 会自动维护 `.gitignore` 受管区块（含 `.env`）；若项目已有 `.gitignore`，会保留原内容后追加。

### 其他平台

从 Releases 下载对应平台二进制（Linux / macOS × amd64 / arm64），解压后加入 `PATH`。

源码构建（需 Go 1.26+）：

```bash
cd app && go build -o litkit ./cmd/litkit
```

## 快速开始

项目规范可用 `litkit spec show` 查看，编辑后用 `litkit spec validate` 校验、`litkit spec diff` 比较。升级前运行 `litkit init --refresh --dry-run`。已有改动默认保留。

例如 `litkit init --type empirical --lang zh --subtype cohort --study-facts` 会按需生成研究事实表。期刊名仅留档，手稿与文本导出的样式优先使用 `-s`，其次取 `citation.style`。书稿和标书目前只提供中文模板。

```powershell
# 在项目根目录执行
litkit init                                            # 1. 交互向导：工作目录/类型/语言/期刊；生成项目 .env + .litkit/（也可用 --type empirical --lang zh）
litkit search "retrieval augmented generation" -n 3    # 2. 跨源检索（输出 JSON）
litkit lib add --doi 10.5555/3295222.3295349           # 3. DOI 反查并入库
litkit fetch <citeKey>                                 # 4. 取回全文（Unpaywall OA → 可选 Sci-Hub）
litkit manuscript draft.md --lang zh                   # 5. 手稿排版（[@citeKey] → [1][2]）
litkit manuscript draft.md --preview                   # 5b. 预览版，便于人工核查
litkit lint init --type empirical --lang zh            # 6. 生成撰写约束（已有工作目录时补齐）
litkit verify chapter1.md --mode chapter               # 6b. 单章检查
litkit fix chapter1.md --dry-run                       # 6c. 逐行预览可修项
litkit verify draft.md --report citation-refs          # 6d. 引用相关性 LLM 评分（需配置模型凭据）
```

## 接口与文档

- **CLI**：所有命令输出 JSON（`--full` 输出完整元数据）；`litkit --help` 自描述。
- 新手上路：[`QUICKSTART.txt`](QUICKSTART.txt)（纯文本，逐步骤讲解，随安装包与发布归档分发）。
- 完整接口契约（CLI / 数据模型）见 [`.harness/specs/reference/api.md`](.harness/specs/reference/api.md)。

| 文档                       | 位置                                                                              |
| -------------------------- | --------------------------------------------------------------------------------- |
| 需求基线（PRD）            | [`.harness/specs/requirements/PRD.md`](.harness/specs/requirements/PRD.md)       |
| 架构与数据流               | [`.harness/specs/architecture/`](.harness/specs/architecture/)                   |
| 接口规范（CLI / 数据模型） | [`.harness/specs/reference/api.md`](.harness/specs/reference/api.md)             |
| 开发计划                   | [`.harness/specs/plans/roadmap.md`](.harness/specs/plans/roadmap.md)             |
| 开发约定 / 门禁            | [`.harness/specs/conventions/process.md`](.harness/specs/conventions/process.md) |

## 未来规划

> 详细里程碑见 [roadmap.md](.harness/specs/plans/roadmap.md)。已发布 M1–M6；M7（本地库中文检索与二期源）、M8（LLM 引用相关性评分）进行中——M8 核心已落地（Scorer / ScorerEngine 多模型扇出 / 引用句抽取 / `citation_scores` 缓存 / `verify --report citation-refs`），余多模型选型 POC 与人工标注集阈值校准。延伸方向：

- **图表生成**：直接产出 SVG（森林图 / PRISMA 流程图 / 纳入文献统计），数据来自本地库。
- **系统综述 `litkit review`**：PRISMA 工作流（检索→去重→筛选→纳入清单→森林图数据）。
- **统计分析**：封装 R/Rscript 执行检验（可选依赖），数据交接、回读结果进稿件。
- **AI 质性研究分析**：LLM 辅助质性编码与主题分析（独立命令族）。

## 开发

```bash
# 全量门禁（gofmt → build → lint → vet → test → arch-check → sync）
powershell -File .harness/constraints/gate.ps1    # Windows
bash .harness/constraints/gate.sh                 # Linux/macOS
```

## License

[Apache-2.0](LICENSE). Copyright © 2026 [YnLo](https://www.ynlo.top/).
