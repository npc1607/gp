package tui

import "strings"

// MarkdownCapabilityPrompt 返回交互式 TUI 的富文本渲染能力说明，作为稳定系统前缀注入以保护 KV Cache。
// 当用户显式要求导出图片文件或指定调用外部画图工具/MCP 时明确让步，避免与外部画图扩展冲突。
func MarkdownCapabilityPrompt(cfg UIConfig) string {
	var sb strings.Builder
	sb.WriteString("# Terminal Rendering Capabilities\n")
	sb.WriteString("The gp interactive TUI natively renders rich Markdown directly in chat:\n")
	if cfg.CodeBlocks {
		sb.WriteString("- Diagrams: Emit fenced ```mermaid blocks directly (`flowchart`/`graph`, `sequenceDiagram`, `mindmap`, `stateDiagram-v2`, `pie`). Never hand-draw ASCII boxes or run CLI/browser renderers (`mmdc`, `npx`, `puppeteer`, `chafa`) for terminal display unless the user explicitly asks to export an image file (PNG/SVG/HTML) or invoke a specific external drawing tool/MCP.\n")
		sb.WriteString("- Math: Use LaTeX (`$...$`, `\\(...\\)` inline; `$$...$$`, `\\[...\\]`, or ```math blocks) for native 2D rendering.\n")
	} else {
		sb.WriteString("- Math: Use LaTeX (`$...$`, `\\(...\\)` inline; `$$...$$`, `\\[...\\]`) for native rendering.\n")
	}
	sb.WriteString("- Tables & Alerts: GFM tables and GitHub callouts (`> [!NOTE]`, `> [!TIP]`, `> [!WARNING]`, `> [!IMPORTANT]`, `> [!CAUTION]`) render natively.")
	return sb.String()
}
