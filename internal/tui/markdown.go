package tui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
)

// blockCache 对已闭合的历史 Markdown 逻辑块做渲染缓存，避免流式 30fps 刷新时重复解析整篇长文
type mdBlockCache struct {
	mu    sync.Mutex
	items map[string][]string
	order []string
}

const maxCachedBlocks = 512

var globalMDBlockCache = &mdBlockCache{
	items: make(map[string][]string, 128),
}

func (c *mdBlockCache) getOrRender(key string, render func() []string) []string {
	c.mu.Lock()
	if hit, ok := c.items[key]; ok {
		out := append([]string(nil), hit...)
		c.mu.Unlock()
		return out
	}
	c.mu.Unlock()

	rendered := render()

	c.mu.Lock()
	if _, exists := c.items[key]; !exists {
		if len(c.order) >= maxCachedBlocks {
			evict := c.order[0]
			c.order = c.order[1:]
			delete(c.items, evict)
		}
		c.order = append(c.order, key)
	}
	c.items[key] = append([]string(nil), rendered...)
	c.mu.Unlock()
	return rendered
}

func mdThemeCacheSalt(t Theme, cfg UIConfig, width int) string {
	return fmt.Sprintf("w=%d|cb=%v|sd=%v/%d|hs=%v|ic=%v|a=%s|t=%s|m=%s|k=%s|fn=%s|st=%s|b=%s|s=%s|wr=%s|er=%s",
		width, cfg.CodeBlocks, cfg.SplitDiff, cfg.SplitDiffMinWidth,
		cfg.HexSwatches, cfg.Icons, t.Accent, t.Text, t.Muted, t.SyntaxKeyword,
		t.SyntaxFunction, t.SyntaxString, t.BorderMuted, t.Success, t.Warning, t.Error)
}

// RenderMarkdownWithCodeBlocks 将 Markdown 文本渲染为终端行，支持块级缓存、GFM 表格、分级标题、
// 列表悬挂缩进、GitHub Callouts、多语言词法高亮、分栏 diff 与行内富文本格式。
func RenderMarkdownWithCodeBlocks(text string, width int, t Theme, cfg UIConfig, frameColor lipgloss.Color, insideFrame bool) []string {
	if width < 8 {
		width = 8
	}
	_ = frameColor
	_ = insideFrame

	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")
	salt := mdThemeCacheSalt(t, cfg, width)

	var out []string
	i := 0
	for i < len(rawLines) {
		raw := rawLines[i]
		trimmed := strings.TrimSpace(raw)

		// 1. 空行
		if trimmed == "" {
			out = append(out, "")
			i++
			continue
		}

		// 2. 围栏代码块 (``` 或 ~~~)，支持流式未闭合代码块实时渲染
		if marker, lang, ok := parseFenceOpen(trimmed); ok {
			endIdx := i + 1
			closed := false
			for endIdx < len(rawLines) {
				if isFenceClose(strings.TrimSpace(rawLines[endIdx]), marker) {
					closed = true
					break
				}
				endIdx++
			}
			bodyLines := rawLines[i+1 : endIdx]
			renderFence := func() []string {
				return renderCodeFenceBlock(lang, bodyLines, closed, width, t, cfg)
			}
			if closed {
				blockKey := salt + "|fence|" + lang + "|" + strings.Join(bodyLines, "\n")
				out = append(out, globalMDBlockCache.getOrRender(blockKey, renderFence)...)
				i = endIdx + 1
			} else {
				out = append(out, renderFence()...)
				i = endIdx
			}
			continue
		}

		// 2.5 块级 LaTeX 数学公式 ($$...$$ 或 \[...\])，支持单行、多行与流式未闭合块
		if expr, nextIdx, closed, ok := parseDisplayMathBlock(rawLines, i); ok {
			renderMath := func() []string {
				return renderDisplayMathBlock(expr, closed, width, t)
			}
			if closed {
				blockKey := salt + "|math|" + expr
				out = append(out, globalMDBlockCache.getOrRender(blockKey, renderMath)...)
			} else {
				out = append(out, renderMath()...)
			}
			i = nextIdx
			continue
		}

		// 3. ATX 标题 (# ~ ######)
		if level, headingText, ok := parseATXHeading(trimmed); ok {
			blockKey := salt + fmt.Sprintf("|h%d|", level) + headingText
			out = append(out, globalMDBlockCache.getOrRender(blockKey, func() []string {
				return renderHeadingBlock(level, headingText, width, t, cfg)
			})...)
			i++
			continue
		}

		// 4. 水平分割线 (--- / *** / ___)
		if isThematicBreak(trimmed) {
			out = append(out, t.Fg(t.BorderMuted, strings.Repeat("─", width)))
			i++
			continue
		}

		// 5. GFM 表格（包含流式判定：至少存在分隔行才按表格渲染）
		if tbl, nextIdx, ok := parseMarkdownTable(rawLines, i); ok {
			closed := nextIdx < len(rawLines)
			renderTbl := func() []string {
				return renderMarkdownTable(tbl, width, t, cfg)
			}
			if closed {
				blockKey := salt + "|tbl|" + strings.Join(rawLines[i:nextIdx], "\n")
				out = append(out, globalMDBlockCache.getOrRender(blockKey, renderTbl)...)
			} else {
				out = append(out, renderTbl()...)
			}
			i = nextIdx
			continue
		}

		// 6. 引用块 / GitHub Alert Callout (> [!NOTE] ...)
		if strings.HasPrefix(trimmed, ">") {
			j := i + 1
			for j < len(rawLines) && strings.HasPrefix(strings.TrimSpace(rawLines[j]), ">") {
				j++
			}
			qLines := rawLines[i:j]
			closed := j < len(rawLines)
			renderQuote := func() []string {
				return renderBlockquoteLines(qLines, width, t, cfg)
			}
			if closed {
				blockKey := salt + "|quote|" + strings.Join(qLines, "\n")
				out = append(out, globalMDBlockCache.getOrRender(blockKey, renderQuote)...)
			} else {
				out = append(out, renderQuote()...)
			}
			i = j
			continue
		}

		// 7. 列表项（无序 / 有序 / 任务列表，带悬挂缩进）
		if item, ok := parseListItem(raw); ok {
			out = append(out, renderListItemWithHangingIndent(item, width, t, cfg)...)
			i++
			continue
		}

		// 8. 普通段落行（支持历史闭合段落缓存）
		isLastLine := i == len(rawLines)-1
		if !isLastLine {
			blockKey := salt + "|p|" + raw
			out = append(out, globalMDBlockCache.getOrRender(blockKey, func() []string {
				return wrapStyledLine(renderInlineMarkdown(raw, t, cfg), width)
			})...)
		} else {
			out = append(out, wrapStyledLine(renderInlineMarkdown(raw, t, cfg), width)...)
		}
		i++
	}

	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func parseFenceOpen(trimmed string) (marker string, lang string, ok bool) {
	for _, m := range []string{"```", "~~~"} {
		if after, found := strings.CutPrefix(trimmed, m); found {
			// 至少 3 个相同围栏字符
			fenceLen := len(m)
			for fenceLen < len(trimmed) && trimmed[fenceLen] == m[0] {
				fenceLen++
			}
			fullMarker := trimmed[:fenceLen]
			info := strings.TrimSpace(trimmed[fenceLen:])
			if m == "```" && strings.Contains(info, "`") {
				return "", "", false // 这是行内多反引号代码，不是围栏块
			}
			_ = after
			if idx := strings.IndexAny(info, " \t"); idx >= 0 {
				info = info[:idx]
			}
			return fullMarker, info, true
		}
	}
	return "", "", false
}

func isFenceClose(trimmed, openMarker string) bool {
	if openMarker == "" || len(trimmed) < len(openMarker) {
		return false
	}
	ch := openMarker[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	return n >= len(openMarker) && strings.TrimSpace(trimmed[n:]) == ""
}

func isMathFenceLang(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "math", "latex", "tex":
		return true
	default:
		return false
	}
}

func parseDisplayMathBlock(lines []string, startIdx int) (expr string, nextIdx int, closed bool, ok bool) {
	trimmed := strings.TrimSpace(lines[startIdx])
	var openDelim, closeDelim string
	switch {
	case strings.HasPrefix(trimmed, "$$"):
		openDelim, closeDelim = "$$", "$$"
	case strings.HasPrefix(trimmed, `\[`):
		openDelim, closeDelim = `\[`, `\]`
	default:
		return "", 0, false, false
	}

	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, openDelim))
	if endIdx := strings.Index(rest, closeDelim); endIdx >= 0 && strings.TrimSpace(rest[endIdx+len(closeDelim):]) == "" {
		return strings.TrimSpace(rest[:endIdx]), startIdx + 1, true, true
	}

	var body []string
	if rest != "" {
		body = append(body, rest)
	}
	for j := startIdx + 1; j < len(lines); j++ {
		tLine := strings.TrimSpace(lines[j])
		if strings.HasSuffix(tLine, closeDelim) {
			before := strings.TrimSpace(strings.TrimSuffix(tLine, closeDelim))
			if before != "" {
				body = append(body, before)
			}
			return strings.Join(body, "\n"), j + 1, true, true
		}
		body = append(body, lines[j])
	}

	// 流式未闭合 \[...\] 仅在独立 \[ 行或已出现 LaTeX 反斜杠时才按数学块处理，避免误伤普通转义方括号
	if openDelim == `\[` && rest != "" && !strings.Contains(rest, `\`) && len(body) <= 1 {
		return "", 0, false, false
	}
	return strings.Join(body, "\n"), len(lines), false, true
}

func renderDisplayMathBlock(expr string, closed bool, width int, t Theme) []string {
	var out []string
	out = append(out, LabeledRule(width, t, t.BorderMuted, t.Fg(t.SyntaxOperator, "math"), "left", 1))
	bodyLines := renderDisplayMath(expr)
	if len(bodyLines) == 0 {
		if !closed {
			out = append(out, "  "+t.ItalicFg(t.Dim, "…"))
		}
	} else {
		for _, ml := range bodyLines {
			out = append(out, t.Fg(t.SyntaxOperator, ClipToWidth("  "+ml, width, "…")))
		}
	}
	if closed {
		out = append(out, t.Fg(t.BorderMuted, strings.Repeat("─", width)))
	} else {
		out = append(out, LabeledRule(width, t, t.BorderMuted, t.ItalicFg(t.Dim, "streaming…"), "right", 1))
	}
	return out
}

func renderCodeFenceBlock(lang string, lines []string, closed bool, width int, t Theme, cfg UIConfig) []string {
	if cfg.CodeBlocks && isMathFenceLang(lang) {
		return renderDisplayMathBlock(strings.Join(lines, "\n"), closed, width, t)
	}
	if cfg.CodeBlocks && isDiagramFenceLang(lang) {
		if rendered, ok := renderDiagramFenceBlock(lang, lines, closed, width, t, cfg); ok {
			return rendered
		}
	}
	var out []string
	dispLang := lang
	if dispLang == "" {
		dispLang = "code"
	}
	if !cfg.CodeBlocks {
		out = append(out, t.Fg(t.Muted, "```"+lang))
		for _, fl := range lines {
			out = append(out, t.Fg(t.Text, ClipToWidth(fl, width, "…")))
		}
		if closed {
			out = append(out, t.Fg(t.Muted, "```"))
		}
		return out
	}

	chip := CopyChip(cfg.Icons)
	openLabel := t.Fg(t.Muted, dispLang) + " " + t.Fg(t.Accent, chip)
	out = append(out, LabeledRule(width, t, t.BorderMuted, openLabel, "left", 1))

	if strings.EqualFold(dispLang, "diff") && cfg.SplitDiff && width >= cfg.SplitDiffMinWidth {
		var oldLines, newLines []string
		for _, fl := range lines {
			switch {
			case strings.HasPrefix(fl, "---"), strings.HasPrefix(fl, "+++"), strings.HasPrefix(fl, "@@"), strings.HasPrefix(fl, "diff "):
				continue
			case strings.HasPrefix(fl, "-"):
				oldLines = append(oldLines, strings.TrimPrefix(fl, "-"))
			case strings.HasPrefix(fl, "+"):
				newLines = append(newLines, strings.TrimPrefix(fl, "+"))
			default:
				clean := strings.TrimPrefix(fl, " ")
				oldLines = append(oldLines, clean)
				newLines = append(newLines, clean)
			}
		}
		out = append(out, RenderSplitDiff(strings.Join(oldLines, "\n"), strings.Join(newLines, "\n"), width, 0, true, cfg.SplitDiffMinWidth, t)...)
	} else {
		codeW := max(width-1, 6)
		contPrefix := " " + t.Fg(t.Dim, "↪ ")
		contW := max(width-3, 4)
		for _, fl := range lines {
			expanded := strings.ReplaceAll(fl, "\t", "    ")
			highlighted := HighlightCodeLine(expanded, dispLang, t)
			if VisibleWidth(highlighted) <= codeW {
				out = append(out, " "+highlighted)
				continue
			}
			// 超宽代码行做柔和折行（首行直接输出，续行标 ↪，避免截断丢内容）
			wrapped := wrapStyledLine(highlighted, codeW)
			for wi, wl := range wrapped {
				if wi == 0 {
					out = append(out, " "+wl)
				} else {
					out = append(out, contPrefix+ClipToWidth(wl, contW, "…"))
				}
			}
		}
	}

	if closed {
		out = append(out, t.Fg(t.BorderMuted, strings.Repeat("─", width)))
	} else {
		out = append(out, LabeledRule(width, t, t.BorderMuted, t.ItalicFg(t.Dim, "streaming…"), "right", 1))
	}
	return out
}

func parseATXHeading(trimmed string) (level int, text string, ok bool) {
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if len(trimmed) > level && trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, "", false
	}
	text = strings.TrimSpace(trimmed[level:])
	text = strings.TrimRight(text, "# ")
	return level, text, true
}

func renderHeadingBlock(level int, text string, width int, t Theme, _ UIConfig) []string {
	switch level {
	case 1:
		wrapped := wrapStyledLine(t.BoldFg(t.Accent, text), width)
		ruleW := min(max(VisibleWidth(text)+2, 8), width)
		wrapped = append(wrapped, t.Fg(t.BorderMuted, strings.Repeat("─", ruleW)))
		return wrapped
	case 2:
		prefix := t.Fg(t.Accent, "▸ ")
		return renderWithHangingPrefix(prefix, t.BoldFg(t.Accent, text), width)
	case 3:
		return wrapStyledLine(t.BoldFg(t.SyntaxOperator, text), width)
	default:
		return wrapStyledLine(t.BoldFg(t.Muted, text), width)
	}
}

func isThematicBreak(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	clean := strings.ReplaceAll(trimmed, " ", "")
	if len(clean) < 3 {
		return false
	}
	ch := clean[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	return strings.Trim(clean, string(ch)) == ""
}

func renderBlockquoteLines(lines []string, width int, t Theme, cfg UIConfig) []string {
	type alertStyle struct {
		label string
		color lipgloss.Color
	}
	alerts := map[string]alertStyle{
		"[!NOTE]":      {label: "Note", color: t.Accent},
		"[!TIP]":       {label: "Tip", color: t.Success},
		"[!IMPORTANT]": {label: "Important", color: t.SyntaxKeyword},
		"[!WARNING]":   {label: "Warning", color: t.Warning},
		"[!CAUTION]":   {label: "Caution", color: t.Error},
	}

	var out []string
	barColor := t.BorderMuted
	startIdx := 0

	firstBody := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[0]), ">"))
	upperFirst := strings.ToUpper(firstBody)
	for tag, st := range alerts {
		if upperFirst == tag || strings.HasPrefix(upperFirst, tag+" ") {
			barColor = st.color
			rest := strings.TrimSpace(firstBody[len(tag):])
			header := t.Fg(barColor, "▎ ") + t.BoldFg(barColor, st.label)
			if rest != "" {
				header += " " + t.Fg(t.Text, renderInlineMarkdown(rest, t, cfg))
			}
			out = append(out, wrapStyledLine(header, width)...)
			startIdx = 1
			break
		}
	}

	for idx := startIdx; idx < len(lines); idx++ {
		body := strings.TrimSpace(lines[idx])
		depth := 0
		for strings.HasPrefix(body, ">") {
			depth++
			body = strings.TrimSpace(body[1:])
		}
		prefix := strings.Repeat(t.Fg(barColor, "▎ "), max(depth, 1))
		if body == "" {
			out = append(out, strings.TrimRight(prefix, " "))
			continue
		}
		if item, ok := parseListItem(body); ok {
			prefW := VisibleWidth(prefix)
			subLines := renderListItemWithHangingIndent(item, max(width-prefW, 8), t, cfg)
			for _, sl := range subLines {
				out = append(out, prefix+sl)
			}
			continue
		}
		styled := t.ItalicFg(t.Muted, renderInlineMarkdown(body, t, cfg))
		out = append(out, renderWithHangingPrefix(prefix, styled, width)...)
	}
	return out
}

type parsedListItem struct {
	indent  int
	prefix  string
	body    string
	isTask  bool
	checked bool
}

func parseListItem(raw string) (parsedListItem, bool) {
	trimmedLeft := strings.TrimLeft(raw, " \t")
	leadRaw := raw[:len(raw)-len(trimmedLeft)]
	indent := 0
	for i := 0; i < len(leadRaw); i++ {
		if leadRaw[i] == '\t' {
			indent += 2
		} else {
			indent++
		}
	}

	// 无序列表: - / * / +
	if len(trimmedLeft) >= 2 && (trimmedLeft[0] == '-' || trimmedLeft[0] == '*' || trimmedLeft[0] == '+') && trimmedLeft[1] == ' ' {
		rest := trimmedLeft[2:]
		if after, ok := strings.CutPrefix(rest, "[ ] "); ok {
			return parsedListItem{indent: indent, body: strings.TrimSpace(after), isTask: true, checked: false}, true
		}
		if after, ok := strings.CutPrefix(rest, "[x] "); ok {
			return parsedListItem{indent: indent, body: strings.TrimSpace(after), isTask: true, checked: true}, true
		}
		if after, ok := strings.CutPrefix(rest, "[X] "); ok {
			return parsedListItem{indent: indent, body: strings.TrimSpace(after), isTask: true, checked: true}, true
		}
		bullets := []string{"•", "◦", "▪"}
		lvl := min(indent/2, len(bullets)-1)
		return parsedListItem{indent: indent, prefix: bullets[lvl] + " ", body: rest}, true
	}

	// 有序列表: 1. text / 1) text
	dotIdx := 0
	for dotIdx < len(trimmedLeft) && dotIdx < 4 && trimmedLeft[dotIdx] >= '0' && trimmedLeft[dotIdx] <= '9' {
		dotIdx++
	}
	if dotIdx > 0 && dotIdx+1 < len(trimmedLeft) && (trimmedLeft[dotIdx] == '.' || trimmedLeft[dotIdx] == ')') && trimmedLeft[dotIdx+1] == ' ' {
		numLabel := trimmedLeft[:dotIdx+1] + " "
		return parsedListItem{indent: indent, prefix: numLabel, body: trimmedLeft[dotIdx+2:]}, true
	}

	return parsedListItem{}, false
}

func renderListItemWithHangingIndent(item parsedListItem, width int, t Theme, cfg UIConfig) []string {
	indentStr := strings.Repeat(" ", min(item.indent, max(width/3, 0)))
	var marker string
	switch {
	case item.isTask && item.checked:
		marker = t.Fg(t.Success, "☑ ")
	case item.isTask:
		marker = t.Fg(t.Muted, "☐ ")
	default:
		marker = t.Fg(t.Accent, item.prefix)
	}
	prefix := indentStr + marker
	body := renderInlineMarkdown(item.body, t, cfg)
	return renderWithHangingPrefix(prefix, body, width)
}

func renderWithHangingPrefix(prefix, body string, width int) []string {
	prefW := VisibleWidth(prefix)
	if width <= prefW+4 {
		return wrapStyledLine(prefix+body, width)
	}
	bodyW := width - prefW
	wrapped := wrapStyledLine(body, bodyW)
	hang := strings.Repeat(" ", prefW)
	out := make([]string, len(wrapped))
	for i, wl := range wrapped {
		if i == 0 {
			out[i] = prefix + wl
		} else {
			out[i] = hang + wl
		}
	}
	return out
}
