# 错误码参考 — litkit

---
last_updated: 2026-12-26
status: active
owner: litkit-core
---

## CLI 退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 运行错误、严格检查未通过、文献身份冲突导致入库失败或无法安全写入 PDF |
| 2 | 参数错误，包括互斥参数、指定项目规范缺失或文件导出时同键冲突 |
| 3 | 部分源失败但部分成功 |

显式代理无效时保留本地命令，网络请求失败。无法核实归属的 PDF 保留原文件，不影响已缓存正文的读取或文献条目的删除。

## 单源失败记录（SourceError）

单源失败不中断整体，归入 `SearchResult.Errors`：

```json
{ "source": "pubmed", "error": "timeout" }
```

## 验证问题（VerifyIssue 三要素）

```json
{
  "ruleId": "R3-2",
  "problem": "中英文之间缺少空格",
  "suggestion": "在中文与英文/数字之间插入一个空格",
  "location": { "line": 12, "column": 8 },
  "severity": "error"
}
```

## 规则

- 新增业务错误必须在本文件登记
- 新增错误码必须在测试中覆盖对应错误分支
- 内部错误统一 `%w` 包装上下文（见 [`../conventions/error-handling.md`](../conventions/error-handling.md)）
