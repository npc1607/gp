package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

func TestMarkdown_HeadingsListsHangingIndentAndTasks(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	src := strings.Join([]string{
		"# Title H1",
		"## Section H2",
		"### Subsection H3",
		"1. First ordered item that is intentionally quite long so it wraps cleanly with hanging indentation",
		"   - Nested bullet item",
		"- [x] Completed task",
		"- [ ] Pending task",
	}, "\n")

	lines := RenderMarkdownWithCodeBlocks(src, 44, th, cfg, th.Accent, false)
	plain := ansi.Strip(strings.Join(lines, "\n"))

	if !strings.Contains(plain, "Title H1\n────────") {
		t.Fatalf("expected H1 underline, got:\n%s", plain)
	}
	if !strings.Contains(plain, "▸ Section H2") {
		t.Fatalf("expected H2 prefix ▸, got:\n%s", plain)
	}
	if !strings.Contains(plain, "☑ Completed task") || !strings.Contains(plain, "☐ Pending task") {
		t.Fatalf("expected task checkboxes, got:\n%s", plain)
	}
	if !strings.Contains(plain, "◦ Nested bullet item") {
		t.Fatalf("expected nested bullet ◦, got:\n%s", plain)
	}
	// 验证有序列表折行悬挂缩进：续行不得顶格出现
	for _, l := range strings.Split(plain, "\n") {
		if strings.Contains(l, "wraps") || strings.Contains(l, "hanging") {
			if !strings.HasPrefix(l, "   ") {
				t.Fatalf("expected hanging indent on wrapped ordered list line, got: %q\nfull:\n%s", l, plain)
			}
		}
		if w := ansi.StringWidth(l); w > 44 {
			t.Fatalf("line exceeded width 44 (got %d): %q", w, l)
		}
	}
}

func TestMarkdown_GFMTablesCJKAndWrapping(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	src := strings.Join([]string{
		"| 模块 | 状态 | 说明 |",
		"| :--- | :---: | ---: |",
		"| 表格 | **完成** | 支持中英文宽字符对齐与长单元格自动折行不破框 |",
		"| `code` | ok | #89b4fa |",
	}, "\n")

	lines := RenderMarkdownWithCodeBlocks(src, 46, th, cfg, th.Accent, false)
	plain := ansi.Strip(strings.Join(lines, "\n"))

	for _, want := range []string{"┌", "┬", "┐", "├", "┼", "┤", "└", "┴", "┘", "完成", "`code`", "● #89b4fa"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in rendered table, got:\n%s", want, plain)
		}
	}
	for i, l := range strings.Split(plain, "\n") {
		if w := ansi.StringWidth(l); w > 46 {
			t.Fatalf("table line %d exceeded width 46 (got %d): %q\nfull:\n%s", i, w, l, plain)
		}
	}

	// 流式半截表格（仅有第一行，尚无分隔行）不应提前渲染成框线造成闪烁
	partial := RenderMarkdownWithCodeBlocks("| 模块 | 状态 |", 46, th, cfg, th.Accent, false)
	if strings.Contains(ansi.Strip(strings.Join(partial, "\n")), "┌") {
		t.Fatalf("expected partial single-row table not to draw table frame yet, got:\n%v", partial)
	}
}

func TestMarkdown_InlineLinksEscapesUnderscoresAndMultiTicks(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	src := `Check user_id_list, [Docs](https://go.dev/doc), ~~old~~, *em*, **bold**, ` + "``a`b #123456``" + `, and \*escaped\*.`
	lines := RenderMarkdownWithCodeBlocks(src, 120, th, cfg, th.Accent, false)
	plain := ansi.Strip(strings.Join(lines, "\n"))

	// snake_case 下划线绝不能被误吃成斜体
	if !strings.Contains(plain, "user_id_list") {
		t.Fatalf("expected snake_case preserved, got:\n%s", plain)
	}
	if !strings.Contains(plain, "Docs (https://go.dev/doc)") {
		t.Fatalf("expected formatted markdown link, got:\n%s", plain)
	}
	if !strings.Contains(plain, "`a`b #123456`") || strings.Contains(plain, "● #123456") {
		t.Fatalf("expected multi-backtick inline code protected from hex swatch, got:\n%s", plain)
	}
	if !strings.Contains(plain, "*escaped*") {
		t.Fatalf("expected backslash-escaped asterisks preserved, got:\n%s", plain)
	}
}

func TestMarkdown_AlertsCodeHighlightAndUnclosedStreamingFence(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	src := strings.Join([]string{
		"> [!TIP]",
		"> Use `ext_call` for extensions.",
		"",
		"```go",
		`func hello() { return "world_value_that_is_very_long_for_wrapping_check" }`,
	}, "\n")

	lines := RenderMarkdownWithCodeBlocks(src, 52, th, cfg, th.Accent, false)
	plain := ansi.Strip(strings.Join(lines, "\n"))

	if !strings.Contains(plain, "▎ Tip") || !strings.Contains(plain, "▎ Use `ext_call`") {
		t.Fatalf("expected alert callout rendering, got:\n%s", plain)
	}
	// 未闭合的流式代码块也应实时渲染高亮与 ↪ 折行，并在底部标 streaming…
	if !strings.Contains(plain, "↪") || !strings.Contains(plain, "streaming…") {
		t.Fatalf("expected unclosed streaming fence with soft wrap ↪ and streaming… footer, got:\n%s", plain)
	}
	for i, l := range strings.Split(plain, "\n") {
		if w := ansi.StringWidth(l); w > 52 {
			t.Fatalf("line %d exceeded width 52 (got %d): %q\nfull:\n%s", i, w, l, plain)
		}
	}
}

func TestMarkdown_InlineAndDisplayMath(t *testing.T) {
	src := strings.Join([]string{
		`Energy $E = mc^2$, ratio \(\frac{1}{2}\), and Greek $\alpha_i + \beta^2 \ge 0$.`,
		`Currency $5 and $10 or \$100 stays literal.`,
		``,
		`| Name | Formula |`,
		`| --- | --- |`,
		`| Norm | $\Vert x \Vert_2 = \sqrt{x_1^2 + x_2^2}$ |`,
		``,
		`$$`,
		`x = \frac{-b \pm \sqrt{b^2 - 4ac}}{2a}`,
		`$$`,
		``,
		`\[ \sum_{i=1}^{n} i^2 = \frac{n(n+1)(2n+1)}{6} \]`,
		``,
		"```math",
		`f(x) = \begin{cases} x^2, & x \ge 0 \\ -x, & x < 0 \end{cases}`,
		"```",
		``,
		`$$`,
		`A = \begin{pmatrix} 1 & 2 \\ 3 & 4 \end{pmatrix}, \quad y = \sqrt{\frac{a+b}{c}}`,
	}, "\n")

	th := DefaultTheme()
	cfg := DefaultUIConfig()
	lines := RenderMarkdownWithCodeBlocks(src, 64, th, cfg, th.Text, true)
	plain := ansi.Strip(strings.Join(lines, "\n"))

	for _, want := range []string{
		"E = mc²",
		"1/2",
		"αᵢ + β² ≥ 0",
		"$5 and $10 or $100",
		"‖x‖₂ = √(x₁² + x₂²)",
		"math",
		"-b ± √(b² - 4ac)",
		"───────────────", // 2D fraction bar
		"n",
		"∑",
		"i = 1",
		"⎧",  // cases stretched left brace
		"⎛",  // pmatrix stretched parens
		"╲│", // 2D multi-line sqrt
		"streaming…",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected rendered math output to contain %q, got:\n%s", want, plain)
		}
	}

	// 严格校验无行溢出宽度 64
	for i, l := range strings.Split(plain, "\n") {
		if w := ansi.StringWidth(l); w > 64 {
			t.Fatalf("math line %d exceeded width 64 (got %d): %q\nfull:\n%s", i, w, l, plain)
		}
	}
}

func TestMarkdown_MermaidMindmapAndSequence(t *testing.T) {
	src := strings.Join([]string{
		"```mermaid",
		"mindmap",
		"  root((gp 引擎))",
		"    (Markdown)",
		"      [GFM 表格]",
		"      {数学公式 LaTeX}",
		"    [图表系统]",
		"      思维导图",
		"      时序图",
		"```",
		"",
		"```mermaid",
		"sequenceDiagram",
		"  autonumber",
		"  participant U as 用户",
		"  participant G as gp",
		"  participant M as 模型",
		"  U->>G: 发送请求",
		"  G->>M: SSE 推理",
		"  M->>M: 内部思考",
		"  alt 成功",
		"    M-->>G: 流式块",
		"  else 失败",
		"    M-xG: 超时中断",
		"  end",
		"  Note over U,G: 渲染完成",
		"  G-->>U: 展示结果",
		"```",
		"",
		"```mermaid",
		"gantt",
		"  title Roadmap",
		"```",
		"",
		"```mermaid",
		"sequenceDiagram",
		"  A->>B: half open stream",
	}, "\n")

	th := DefaultTheme()
	cfg := DefaultUIConfig()

	for _, width := range []int{72, 44} {
		lines := RenderMarkdownWithCodeBlocks(src, width, th, cfg, th.Text, true)
		plain := ansi.Strip(strings.Join(lines, "\n"))

		for _, want := range []string{
			"mermaid · mindmap",
			"gp 引擎",
			"├──",
			"└──",
			"mermaid · sequence",
			"用户",
			"发送",
			"请求",
			"[alt] 成功",
			"[else] 失败",
			"渲染完成",
			"▶",
			"◀",
			"✕",
			"mermaid", // gantt 降级保留代码标签
			"title Roadmap",
			"streaming…",
		} {
			if !strings.Contains(plain, want) {
				t.Fatalf("width=%d expected output to contain %q, got:\n%s", width, want, plain)
			}
		}

		for i, l := range strings.Split(plain, "\n") {
			if w := ansi.StringWidth(l); w > width {
				t.Fatalf("width=%d line %d exceeded width (got %d): %q\nfull:\n%s", width, i, w, l, plain)
			}
		}
	}
}

func TestMarkdown_MermaidFlowchartStateAndPie(t *testing.T) {
	src := strings.Join([]string{
		"```mermaid",
		"flowchart TD",
		"  subgraph 推理管道",
		"    A([接收请求]) --> B{鉴权校验}",
		"    B -->|通过| C[执行模型推理]",
		"    B -->|失败| D[返回错误并重试]",
		"    D -->|重试| B",
		"  end",
		"  C --> E((完成输出))",
		"```",
		"",
		"```mermaid",
		"flowchart LR",
		"  S1[输入] --> S2[解析] --> S3[排版] --> S4[输出]",
		"```",
		"",
		"```mermaid",
		"stateDiagram-v2",
		"  [*] --> Idle",
		"  Idle --> Running : start",
		"  Running --> [*]",
		"```",
		"",
		"```mermaid",
		"pie showData",
		"  title 延迟耗时分布",
		`  "模型推理" : 65`,
		`  "网络传输" : 25`,
		`  "终端渲染" : 10`,
		"```",
	}, "\n")

	th := DefaultTheme()
	cfg := DefaultUIConfig()

	// 宽屏 96：LR 应水平展开（不降向），包含 ▶
	wideLines := RenderMarkdownWithCodeBlocks(src, 96, th, cfg, th.Text, true)
	widePlain := ansi.Strip(strings.Join(wideLines, "\n"))
	for _, want := range []string{
		"mermaid · flowchart",
		"[推理管道]",
		"◇",
		"▼",
		"◀",
		"mermaid · state",
		"◉ 开始",
		"◎ 结束",
		"mermaid · pie",
		"延迟耗时分布",
		"65.0% (65)",
		"█",
		"▶",
	} {
		if !strings.Contains(widePlain, want) {
			t.Fatalf("wide=96 expected %q, got:\n%s", want, widePlain)
		}
	}
	if strings.Contains(widePlain, "LR→TD") {
		t.Fatalf("wide=96 should keep horizontal LR layout without fallback, got:\n%s", widePlain)
	}
	for i, l := range strings.Split(widePlain, "\n") {
		if w := ansi.StringWidth(l); w > 96 {
			t.Fatalf("wide=96 line %d exceeded width (got %d): %q\nfull:\n%s", i, w, l, widePlain)
		}
	}

	// 窄屏 44：LR 应自动降向为 LR→TD，且所有行不溢出 44
	narrowLines := RenderMarkdownWithCodeBlocks(src, 44, th, cfg, th.Text, true)
	narrowPlain := ansi.Strip(strings.Join(narrowLines, "\n"))
	if !strings.Contains(narrowPlain, "mermaid · flowchart · LR→TD") {
		t.Fatalf("narrow=44 expected LR→TD adaptive fallback header, got:\n%s", narrowPlain)
	}
	for i, l := range strings.Split(narrowPlain, "\n") {
		if w := ansi.StringWidth(l); w > 44 {
			t.Fatalf("narrow=44 line %d exceeded width (got %d): %q\nfull:\n%s", i, w, l, narrowPlain)
		}
	}

	// 回归校验：1) 单节点奇数/偶数宽度直连不产生 1 列小拐弯 └┐；2) LR 扇出多边标签不互盖截断
	paritySrc := strings.Join([]string{
		"```mermaid",
		"flowchart TD",
		"  N1[①浏览器发起请求]",
		"  N2[②网络传输 骨干网]",
		"  N1 --> N2",
		"```",
	}, "\n")
	parityPlain := ansi.Strip(strings.Join(RenderMarkdownWithCodeBlocks(paritySrc, 72, th, cfg, th.Text, true), "\n"))
	// 两个盒子之间只应有直竖线与 ▼，不能出现拐角
	bodyBetween := strings.Split(parityPlain, "①浏览器发起请求")[1]
	bodyBetween = strings.Split(bodyBetween, "②网络传输")[0]
	if strings.ContainsAny(bodyBetween, "┐└") {
		// 节点1底边和节点2顶边本身有 ┐└，但中间连接行不应有多余拐弯：检查至少不存在 ├─┐ 或 └─┐
		if strings.Contains(bodyBetween, "└─") && strings.Contains(bodyBetween, "─┐") {
			// 只有底边/顶边各1对，中间连接走廊不应出现 ┐└ 组合
			linesMid := strings.Split(strings.TrimSpace(bodyBetween), "\n")
			if len(linesMid) > 2 {
				midWire := strings.Join(linesMid[2:len(linesMid)-2], "\n")
				if strings.ContainsAny(midWire, "└┐┌┘") {
					t.Fatalf("expected razor-straight vertical wire between single-node ranks, got:\n%s", parityPlain)
				}
			}
		}
	}

	fanOutLR := strings.Join([]string{
		"```mermaid",
		"flowchart LR",
		"  Client((客户端)) --> Web[Web 端] & App[移动端]",
		"  Web & App ==> GW{{统一网关<br/>TLS + 限流}}",
		"  GW -. 异步审计 .-> MQ[(Kafka 日志库)]",
		"  GW -- 同步路由 --> Svc([核心服务])",
		"  Svc --> DB[(PostgreSQL)]",
		"```",
	}, "\n")
	fanPlain := ansi.Strip(strings.Join(RenderMarkdownWithCodeBlocks(fanOutLR, 110, th, cfg, th.Text, true), "\n"))
	for _, want := range []string{"同步路由", "异步审计", "Web 端", "移动端", "统一网关"} {
		if !strings.Contains(fanPlain, want) {
			t.Fatalf("fanOut LR expected %q without clipping/overwrite, got:\n%s", want, fanPlain)
		}
	}

	// 回归校验：多子图 + 跨层跳过边不遮挡/擦除节点文字（如 server.go / watcher / generate），且词边界不断裂 SSE / SHA-256
	archSrc := strings.Join([]string{
		"```mermaid",
		"flowchart TD",
		"  Agent[LLM Agent / 脚本] --> CLI[cli: generate / create / run / web]",
		"  subgraph web[web/ - Web 控制台]",
		"    Svr[server.go 路由] --> Exec[executor: 单任务互斥 + SSE]",
		"    Exec --> Watch[watcher: tail JSONL]",
		"  end",
		"  subgraph shared[共享基础层 internal/]",
		"    Cfg[config: profiles.json 多环境]",
		"    Tmpl[config_template: LRU + SHA-256 指纹]",
		"  end",
		"  CLI --> Svr & Cfg",
		"  CLI --> Tmpl",
		"  Exec --> Tmpl",
		"```",
	}, "\n")
	archPlain := ansi.Strip(strings.Join(RenderMarkdownWithCodeBlocks(archSrc, 110, th, cfg, th.Text, true), "\n"))
	for _, want := range []string{"server.go", "watcher:", "generate", "SSE", "SHA-256"} {
		if !strings.Contains(archPlain, want) {
			t.Fatalf("multi-subgraph arch expected intact token %q, got:\n%s", want, archPlain)
		}
	}

	capWithBlocks := MarkdownCapabilityPrompt(DefaultUIConfig())
	if !strings.Contains(capWithBlocks, "mermaid") || !strings.Contains(capWithBlocks, "LaTeX") {
		t.Fatalf("expected MarkdownCapabilityPrompt to advertise mermaid and LaTeX when CodeBlocks=true, got:\n%s", capWithBlocks)
	}
	noBlocksCfg := DefaultUIConfig()
	noBlocksCfg.CodeBlocks = false
	capWithoutBlocks := MarkdownCapabilityPrompt(noBlocksCfg)
	if strings.Contains(capWithoutBlocks, "```mermaid") {
		t.Fatalf("expected MarkdownCapabilityPrompt to omit fenced mermaid hint when CodeBlocks=false, got:\n%s", capWithoutBlocks)
	}
}

func TestMarkdown_UTF8CodeHighlightAndMathSafety(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	// 精确复现线上的 34 字节崩溃场景：
	// 修复前 isIdentStart 误将多字节中文首字节 (0xE4) 当成字母拆开，导致后续残留字节 (0xB8 0xAD)
	// 被 []rune 解码成 3 字节 U+FFFD，在 len=34 的行末触发 line[32:35] 越界 Panic。
	exact34 := "var xy = a+b+c+d+e+f+g+h+i+j + 中"
	if len(exact34) != 34 {
		t.Fatalf("expected exact 34-byte reproduction line, got %d", len(exact34))
	}
	got34 := ansi.Strip(HighlightCodeLine(exact34, "go", th))
	if got34 != exact34 || strings.ContainsRune(got34, utf8.RuneError) {
		t.Fatalf("expected exact34 %q preserved without corruption, got %q", exact34, got34)
	}

	// 验证含中文结尾的 Go/Python/SQL 代码行与截断非法 UTF-8 字节不会导致 HighlightCodeLine 切片越界
	cases := []struct {
		lang string
		line string
	}{
		{"go", exact34},
		{"go", "fmt.Println(x) // 测试中文中"},
		{"go", "x := 变量名_测试_中"},
		{"python", "val = 调用(参数) # 备注中"},
		{"sql", "SELECT 字段 FROM 表名 WHERE 状态 = '中'"},
		{"go", "stray invalid utf8 prefix \xe4\xb8"},
		{"python", "single invalid byte \xff"},
	}
	for _, tc := range cases {
		got := ansi.Strip(HighlightCodeLine(tc.line, tc.lang, th))
		if got == "" {
			t.Fatalf("HighlightCodeLine(%q, %q) returned empty", tc.lang, tc.line)
		}
	}

	// 按崩溃堆栈完整链路验证（Transcript.Render -> renderTurnItem -> RenderMarkdownWithCodeBlocks -> HighlightCodeLine）
	tr := NewTranscript("gmodel_latest", "qoder")
	tr.StartTurn(cfg)
	tr.AppendTextDelta("```go\n"+exact34+"\n```", cfg)
	trPlain := ansi.Strip(tr.Render(100, th, cfg, "✻"))
	if !strings.Contains(trPlain, exact34) || strings.ContainsRune(trPlain, utf8.RuneError) {
		t.Fatalf("expected intact exact34 line through Transcript.Render, got:\n%s", trPlain)
	}

	// 验证完整代码块与流式数学公式含中文/截断 UTF-8 时不 panic
	md := "```go\nvar 描述 = 1 // 中文结尾中\nvar bad = \xe4\xb8\n```\n\n$\alpha + \xe4$"
	lines := RenderMarkdownWithCodeBlocks(md, 60, th, cfg, th.Text, true)
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "中文结尾中") {
		t.Fatalf("expected intact CJK UTF-8 line in highlighted code block, got:\n%s", plain)
	}
	_ = renderInlineMath("x + 中文 + \xe4\xb8")
	_ = renderDisplayMath("\\frac{中文}{\xff}")
}
