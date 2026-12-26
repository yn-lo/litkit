# 数据流 — litkit

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

本文描述当前实现。约束见[架构边界](boundaries.md)，目标见 [PRD](../requirements/PRD.md)，现有行为与目标的差距见[审查记录](../plans/review-2026-12-26.md)。

## 1. 检索与入库

1. CLI 解析检索条件、项目白名单和排除列表，显式 `-s` 优先。
2. `core.Searcher.Search` 通过注册表并发调用各源。按注册表顺序汇集结果，适配器返回的错误进入 `errors`，其余来源继续。
3. 各源按自身能力下推条件，客户端按著录年份复查。核对 DOI、PMID、arXiv ID，缺失时结合题名与首位作者匹配。现有弱匹配可能混淆异文和版本。
4. 合并后过滤无摘要及命中排除词的记录。默认逐条写入项目 SQLite 库并回填 citeKey，`--no-store` 跳过开库和写入。缺摘要条目是否入库见 [CLI 契约](../reference/api.md)。
5. 按年份倒序返回，未知年排末尾。`--record` 可另存查询条件与去重结果。默认输出精简摘要，`--full` 包含完整元数据及各源候选。

## 2. 引用与交付

1. `manuscript` 划分 Markdown 区域，查库解析本地句柄。对 DOI、PMID、arXiv ID、题名调用元数据反查，按摘要策略入库。
2. 识别出的未解决项进入 `unresolved`。严格模式发现未解决项时停止写出。稿内已有参考文献时，按 `--keep-references` 选择保留并人工核对。
3. 正式引文和文末列表交给 CSL 引擎。预览由独立 Go 实现生成。交换文件走 BibTeX 和 RIS 导出。
4. 保存同批 Markdown、BibTeX、RIS 及还原映射。可选 Pandoc 转 DOCX。`restore` 校验成稿与映射后还原草稿。

## 3. 核验与修订

1. `verify` 选择规范，按文种、语言、模式、规则与分类过滤。规则检查正文，引用检查另含表格。`--aggregate` 按传入顺序核验同稿多章。
2. 按启用的规则查库、联网核对撤稿、统计时效和自引。引用索引按手稿替换。显式请求 `--report citation-refs` 才尝试模型评分。
3. 文件级报告列出违规位置和建议。报告顶层包含 `passed`、`exitHint` 与人工清单，严格模式下需复核也退出 1。
4. `fix` 单独读取规范并应用可修规则，可预览或备份。写回后须再次核验实际稿。

## 4. 限速与重试

[注册表](../../../app/internal/sources/registry.go)按进程为各检索源分配令牌桶。由源发起请求时取令牌。[HTTP 客户端](../../../app/internal/util/httpclient/client.go)内部对 429、503 退避重试，单次 Retry-After 最多等待 30 秒，受上下文取消约束。当前重试和独立反查未统一通过源端限速器。总预算保护与失败分类目标见 NFR-REL-04 至 06。

## 5. 平台差异

查询字段、时间范围、摘要过滤及凭据能力见[平台矩阵](../reference/platform-matrix.md)。客户端限速值不保证上游共享配额可用。

## 6. 本地库与全文

`lib search` 使用 SQLite LIKE 查询标题、摘要和作者姓名，通配符按字面转义。`lib get` 通过项目内 citeKey 取回记录。只有显式 `fetch` 才按库内键或 DOI 查询全文缓存，未命中时尝试 OA 来源与已配置的备用来源。PDF 保存在下载目录，抽取文本存入项目库。
