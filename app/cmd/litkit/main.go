// litkit 是国内学术写作场景的论文工具包 CLI。
//
// 子命令对应 PRD 7.1 节定义的接口；输出默认 JSON（FR-IFACE-01）。
// 退出码：0 成功 / 1 运行错误 / 2 参数错误 / 3 部分源失败但部分成功（api.md §1.1）。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"litkit/internal/buildinfo"
)

// paramError 表示参数校验错误（退出码 2）。
type paramError struct{ msg string }

func (e *paramError) Error() string { return e.msg }

// exitError 表示以专用退出码结束且不打印错误消息（如部分成功、验证未通过）。
type exitError struct{ code int }

func (e *exitError) Error() string { return fmt.Sprintf("exit code %d", e.code) }

// exitCodeOf 将命令错误映射为进程退出码。
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var pe *paramError
	if errors.As(err, &pe) {
		return 2
	}
	var ee *exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	// Cobra 的参数/子命令校验错误同属参数错误（退出码 2），与 api.md §1.1 一致。
	if isUsageError(err) {
		return 2
	}
	return 1
}

// isUsageError 判断 cobra 的用法类错误（参数个数、未知子命令/旗标）。
func isUsageError(err error) bool {
	s := err.Error()
	return strings.HasPrefix(s, "unknown command") ||
		strings.Contains(s, "arg(s)") ||
		strings.HasPrefix(s, "unknown flag") ||
		strings.HasPrefix(s, "unknown shorthand flag") ||
		strings.HasPrefix(s, "if any flags in the group [") ||
		strings.HasPrefix(s, "at least one of the flags in the group [") ||
		strings.HasPrefix(s, "required flag") ||
		(strings.HasPrefix(s, "invalid argument ") && strings.Contains(s, " flag: ")) ||
		strings.Contains(s, "flag needs an argument")
}

func main() {
	os.Exit(run())
}

// run 执行 CLI 并返回退出码（避免 os.Exit 跳过 defer）。
func run() int {
	d, err := loadDeps()
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return 1
	}
	defer d.Close()
	root := newRootCmd(d)
	if err := root.Execute(); err != nil {
		code := exitCodeOf(err)
		asJSON, _ := root.PersistentFlags().GetBool("json-errors")
		var ee *exitError
		if asJSON {
			kind := "runtime_error"
			switch {
			case code == 2:
				kind = "invalid_argument"
			case code == exitCodePartialFailure:
				kind = "partial_failure"
			case errors.As(err, &ee):
				kind = "check_failed"
			}
			_ = json.NewEncoder(os.Stderr).Encode(map[string]any{"code": kind, "exitCode": code, "message": err.Error()})
		} else if !errors.As(err, &ee) {
			fmt.Fprintln(os.Stderr, "错误:", err.Error())
		}
		return code
	}
	return 0
}

// newRootCmd 构造根命令并注册全部子命令。
func newRootCmd(d *deps) *cobra.Command {
	root := &cobra.Command{
		Use:   "litkit",
		Short: "国内学术写作场景的论文工具包",
		Long: `litkit —— 国内学术写作场景的论文工具包

跨源检索文献（摘要工作流）、生成规范引用（GB/T 7714—2025 / APA / IEEE）、
排版手稿、AI 撰写合规门禁。

输出默认 JSON，可被 AI shell 调用。

配置（工作目录默认当前目录；.env 只在当前目录查找，或由 LITKIT_ENV_FILE / LITKIT_WORK_DIR 显式指定）：
  LITKIT_PROXY_URL   显式代理（http/https/socks5，如 http://127.0.0.1:7890）；
                      设置后全部外呼（检索源/元数据/全文/LLM 评分）统一走代理。
                      网络受限环境（检索报 TLS handshake timeout 等）必配。
  其余配置项见 README「环境变量」一节与 .env.example。
  新手入门：QUICKSTART.txt（随安装包分发，或在仓库根目录）。`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       buildinfo.Version,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			warnIfTemplatesStale(cmd, d.cfg)
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.Println(cmd.UsageString())
			return &paramError{msg: "请使用 --help 查看使用方法"}
		},
	}
	// flag 解析错误同属参数错误（退出码 2），与 paramError 契约一致。
	root.PersistentFlags().Bool("json-errors", false, "将命令错误以含 code、exitCode、message 的 JSON 写入 stderr")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &paramError{msg: err.Error()}
	})
	root.AddCommand(
		newInitCmd(d.cfg),
		newSpecCmd(d.cfg),
		newSearchCmd(d),
		newSourcesCmd(d.registry, d.cfg),
		newMetadataCmd(d.fetcher),
		newFetchCmd(d),
		newManuscriptCmd(d),
		newRestoreCmd(),
		newExportCmd(d),
		newStylesCmd(d.cfg),
		newLibraryCmd(d),
		newRulesCmd(),
		newFixCmd(d.cfg),
		newLintCmd(d.cfg),
		newVerifyCmd(d),
	)
	return root
}
