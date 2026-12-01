package interactive

import (
	"gp/internal/agent"
	"gp/internal/extensions"
	"gp/internal/tui"
)

// registerInteractivePromptContributors 统一注册运行期系统能力说明：
// 1) extensions.directory（与 print/rpc 一致的扩展与工具目录，优先级 20）
// 2) tui.markdown（仅交互式 TUI 启用的终端渲染能力说明，优先级 30）
func registerInteractivePromptContributors(ag *agent.AgentInstance, extReg *extensions.Registry, uiCfg tui.UIConfig) {
	if ag == nil {
		return
	}
	if extReg != nil {
		ag.RegisterPromptContributors(agent.NewFuncPromptContributor(
			"extensions.directory",
			20,
			nil,
			func(agent.PromptContext) string {
				return extReg.RenderDirectoryPrompt()
			},
		))
	}
	ag.RegisterPromptContributors(agent.NewFuncPromptContributor(
		"tui.markdown",
		30,
		func(ctx agent.PromptContext) bool {
			return ctx.IsInteractive
		},
		func(agent.PromptContext) string {
			return tui.MarkdownCapabilityPrompt(uiCfg)
		},
	))
}
