// template_check.go 项目初始化内容过期提示：
// 全局 litkit 已升级但项目模板仍是旧版时，在项目命令执行前向 stderr 打一行提示。

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/config"
	"litkit/internal/lint"
)

// projectTemplateCommands 只有读取项目模板/规范的命令才检查，避免检索类命令反复提示。
var projectTemplateCommands = map[string]bool{
	"verify":     true,
	"manuscript": true,
	"fix":        true,
	"rules":      true,
}

// warnIfTemplatesStale 检查项目受管内容是否落后于当前二进制。
// 仅提示、不阻断、不自动修改，也不污染 stdout 的 JSON 输出。
func warnIfTemplatesStale(cmd *cobra.Command, cfg *config.Config) {
	if cfg.WorkDir == "" || !projectTemplateCommands[cmd.Name()] {
		return
	}
	if !dirExists(filepath.Join(cfg.WorkDir, lint.LitkitDir)) {
		return
	}
	reasons, err := lint.StaleReasons(cfg.WorkDir)
	if err != nil {
		return
	}
	if managedBlocksStale(cfg.WorkDir) {
		reasons = append(reasons, "根 AGENTS.md / .gitignore 受管区块")
	}
	if len(reasons) == 0 {
		return
	}
	fmt.Fprintf(os.Stderr, "litkit: 项目初始化内容落后于当前版本（%s）；运行 `litkit init --refresh` 更新（.env / verifier_models.json 不会被覆盖）\n",
		summarizeReasons(reasons))
}

// summarizeReasons 限制提示长度，避免一次列出几十个文件。
func summarizeReasons(reasons []string) string {
	const max = 3
	if len(reasons) <= max {
		return strings.Join(reasons, "；")
	}
	return strings.Join(reasons[:max], "；") + fmt.Sprintf("；等 %d 项", len(reasons))
}

// managedBlocksStale 判断根 AGENTS.md 与 .gitignore 的受管区块是否缺失或过期。
func managedBlocksStale(dir string) bool {
	return blockStale(filepath.Join(dir, "AGENTS.md"), rootAGENTSBegin, rootAGENTSEnd, rootAGENTSBlock) ||
		blockStale(filepath.Join(dir, ".gitignore"), gitignoreMarker, gitignoreEndMarker, gitignoreBlock)
}

// blockStale 比较文件中 begin/end 标记之间的内容与期望区块是否一致。
func blockStale(path, begin, end, want string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	content := string(data)
	i := strings.Index(content, begin)
	if i < 0 {
		return true
	}
	rest := content[i:]
	j := strings.Index(rest, end)
	if j < 0 {
		return true
	}
	got := rest[:j+len(end)]
	return strings.TrimRight(got, "\n") != strings.TrimRight(want, "\n")
}

// dirExists 判断路径是否存在且为目录。
func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
