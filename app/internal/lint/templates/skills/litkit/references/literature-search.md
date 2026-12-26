# 文献检索与入库

**先确定要核实的论断。** 已知 citeKey 时用 `litkit lib get Kxq Abc` 取所需条目的元数据和摘要。有 DOI、PMID、arXiv ID、题名或作者时先用 `litkit lib search "<关键词>"` 查本地库。

## 跨源检索

```bash
litkit search "postoperative sleep quality" -n 3 --no-store
litkit search "postoperative sleep quality" -s pubmed,openalex --years 5
litkit search "术后 睡眠质量" -s crossref,doaj
```

`--no-store` 只试词，无 citeKey。去掉后正式检索并入库。优先用英文关键词，中文文献可用 Crossref、DOAJ 补充。各源的分词、引号和布尔语法不同。

用 `--record query.json` 留存检索条件和结果。检查 `sources` 下各源的查询参数、窗口、`limitReached` 和过滤数。`upstreamTotal` 为 null 表示总数未知。检查 `warnings` 和 `errors`，退出 3 表示部分源失败，全部失败时退出 1。

| 情形 | 调整 |
|---|---|
| 结果过少 | 默认近 3 年，可用 `--years 10` 放宽，0 不限。`--since 2015` 优先于 `--years`，`-y 2020` 仅查单年 |
| 题名、摘要和关键词未命中 | 将默认 `--mode tiab` 改为 `--mode full` 扩大检索范围。PubMed、arXiv、OpenAlex 区分两档。此选项不下载论文 |
| 噪声过多 | `-n` 限制每源条数（默认 5），`--exclude 词一,词二` 在入库前排除标题或摘要命中项 |
| 查新或补充前沿线索 | 显式指定 `-s biorxiv,medrxiv`，仅筛最近批次。预印本未经同行评议，优先核实正式版本，纳入预印本时标明状态 |
| 需要完整元数据或排查源错误 | 加 `--full` 展开输出，检索范围不变 |

`litkit sources` 查看各源 `enabled`。未指定 `-s` 时，`.env` 的 `LITKIT_SEARCH_SOURCES` 和 `LITKIT_SEARCH_EXCLUDE_SOURCES` 控制默认范围，显式 `-s` 覆盖两者。按需配置 `LITKIT_PUBMED_API_KEY`、`LITKIT_OPENALEX_API_KEY`。检索和反查时会将配置的 `LITKIT_CONTACT_EMAIL` 发给 PubMed、Crossref 和 OpenAlex。

## 读结果与管理文献

- 先看标题、作者、年份和摘要，结合 `venue`、`docType` 判断来源。若预印本有 `publishedDoi`，用 `litkit metadata doi <DOI>` 另查正式版。被引次数不能替代证据核验。无摘要默认过滤，空结果先看 `filteredNoAbstract`。`--keep-no-abstract` 仅展示缺摘要条目，`--allow-no-abstract` 允许其入库，两者互斥。不得据缺失的摘要推断研究结果。
- 仅查询用 `litkit metadata <doi|pmid|arxiv|title> <标识符>`。按标识符入库用 `litkit lib add --doi <DOI>`，也可改用 `--pmid` 或 `--arxiv`。
- 手动入库用 `litkit lib add metadata.json` 或 `litkit lib add -` 从标准输入读 JSON。提供 `title`，默认还需 `abstract`，不得编造。核对标识符，预印本的正式版 DOI 填入 `publishedDoi`。确需用人工概述、AI 摘要或较短作者列表替换原元数据时加 `--replace-metadata`。
- `litkit lib list` 查看简表，`stats` 和 `path` 查看库统计与位置。`litkit lib rm <citeKey>` 会提示已索引的引用数量，删除条目并停用旧键。仅清理能核实归属的 PDF。`fetch` 返回 `warning` 时先核对文件。
- `litkit export --keys Kxq,Abc -f text -s gb7714-2025` 按 CSL 导出。也可用 `--all` 或输入 JSON，格式可选 `bibtex`、`ris`、`text`。

默认根据摘要写作。仅在项目允许且确需核实原文细节时，`litkit fetch <citeKey|DOI>` 才会单独获取并缓存全文，配置见 `.env` 的 `LITKIT_UNPAYWALL_EMAIL` 和下载目录。备用镜像默认关闭。未见原文不得声称核对过全文。
