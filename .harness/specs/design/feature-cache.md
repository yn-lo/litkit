# 功能设计：本地文献库与结果持久化

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

对应 PRD：FR-LIB、FR-CACHE（已并入 FR-LIB）

## 目标

检索结果直接持久化进本地 SQLite 文献库（含摘要约束、cite_key 引用标识），
不做独立 JSON 缓存、不设 TTL：库生命周期由工作目录决定，删除工作目录即删除库。

## 范围

### 包含
- 检索结果自动 upsert 入库（FR-LIB-01）：去重后带摘要论文入库，重复检索核对身份后更新
- dedup_key 用于存储唯一约束。是否同一文献及版本由 FR-SEARCH-02 决定，不能仅按题名或内部 ID 归并。
- 库文件 `WORK_DIR/.litkit/litkit.db`（FR-LIB-03）：随工作目录迁移，无 TTL
- 项目内 cite_key（FR-LIB-06）为 3 至 5 位英文字母，大小写不敏感，删除时登记停用。跨库需核对完整元数据。
- 引用标记 paper_refs 保存规范键、引用句、句子指纹和手稿路径，同句同引幂等。行号由核验时的文稿位置计算。
- 引用评分缓存 citation_scores（FR-LINT-08）：多模型对 (cite_key, sentence_hash) 的评分结果，主键 `(cite_key, sentence_hash, model_id, prompt_version)` 自然失效（改句子 → hash 变 → 自动不命中；改 prompt → version 升 → 旧分不命中），不做 TTL
- 增删查接口（FR-LIB-02）：`litkit lib list | search | rm | stats | path`
- 本地 keyword 检索（FR-LIB-04）：支持 DOI、PMID、arXiv ID 精确查找，以 LIKE 检索标题、摘要及作者姓名，转义通配符。按实测需求评估 FTS5

### 不包含
- 文献管理数据库（Zotero/Mendeley 替代品）
- 独立缓存层（JSON 文件 / TTL）——已删除

## 分层设计

### internal/storage（叶子层）
`store.go`：modernc.org/sqlite（纯 Go 无 CGO）封装——upsert/去重/查询/删除/引用标记；
schema 以 `schema/schema.sql` 单文件管理，`//go:embed` 在 Open 时执行（幂等）。
`citekey.go`：3 字母 cite_key 生成（随机 + 查库去重，空间耗尽升 4/5）。

### internal/core
`search.go`：检索结果去重过滤后调用 store.UpsertPaper 入库并回填 cite_key；
入库失败保留已取得的结果，在 errors 中单独报告，失败条目不分配可用句柄。

### 入口层
`litkit lib` 子命令。

## 关键规则/约束

- 入库默认要求摘要（C8 / FR-LIB-01），显式 `--allow-no-abstract` 可放宽
- 库生命周期由工作目录决定（FR-LIB-03）：无 TTL、无 cache clear
- 目标为保留版本、保护原摘要、避免旧键改指和跨库混淆。当前风险见[审查记录](../plans/review-2026-12-26.md)。
- cite_key 唯一且稳定：论文被重复检索时保持不变
- 远程与本地均按关键词检索，不引入向量检索。

## 测试要求

- [ ] 同一版本重复入库复用 cite_key，弱匹配冲突保留独立记录或显式报歧义，版本关系不改写摘要
- [ ] cite_key 在项目内大小写不敏感，删除后旧稿不改指其他文献
- [x] 无摘要论文默认不入库（FR-LIB-01）
- [x] 增删查：lib list / lib search / lib rm；删除级联清理引用标记
- [x] 引用标记：同句重复引用幂等；引用不存在的 cite_key 被外键拒绝
- [x] 库文件跟随项目工作目录（FR-LIB-03），测试隔离工作目录
- [ ] 本地 keyword：中文文献按关键词/标题/作者命中（FR-LIB-04）
