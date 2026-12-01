package tui

import (
	"strings"
)

type mindmapNode struct {
	label    string
	shape    string // "circle" | "round" | "box" | "diamond" | "plain"
	indent   int
	children []*mindmapNode
}

func parseMermaidMindmap(lines []string) (*mindmapNode, bool) {
	type stackEntry struct {
		node *mindmapNode
	}
	var roots []*mindmapNode
	var stack []stackEntry

	started := false
	for _, raw := range lines {
		expanded := strings.ReplaceAll(raw, "\t", "  ")
		trimmed := strings.TrimSpace(expanded)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		if !started {
			if strings.EqualFold(trimmed, "mindmap") || strings.HasPrefix(strings.ToLower(trimmed), "mindmap ") {
				started = true
				continue
			}
			started = true
		}
		if strings.HasPrefix(trimmed, "::icon(") || strings.HasPrefix(trimmed, ":::") {
			continue
		}

		indent := 0
		for indent < len(expanded) && expanded[indent] == ' ' {
			indent++
		}
		label, shape := cleanMindmapNodeText(trimmed)
		if label == "" {
			continue
		}

		node := &mindmapNode{label: label, shape: shape, indent: indent}
		for len(stack) > 0 && stack[len(stack)-1].node.indent >= indent {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			roots = append(roots, node)
		} else {
			parent := stack[len(stack)-1].node
			parent.children = append(parent.children, node)
		}
		stack = append(stack, stackEntry{node: node})
	}

	if len(roots) == 0 {
		return nil, false
	}
	if len(roots) == 1 {
		return roots[0], true
	}
	return &mindmapNode{
		label:    "mindmap",
		shape:    "round",
		children: roots,
	}, true
}

func cleanMindmapNodeText(s string) (string, string) {
	// 去除行内 ::icon(...) 或 :::class 后缀
	if idx := strings.Index(s, "::icon("); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if idx := strings.Index(s, ":::"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = strings.TrimSpace(strings.TrimPrefix(s, "root"))
	s = strings.TrimSpace(s)

	shape := "plain"
	pairs := []struct {
		open, close, kind string
	}{
		{"((", "))", "circle"},
		{"{{", "}}", "diamond"},
		{"(", ")", "round"},
		{"[", "]", "box"},
		{"{", "}", "diamond"},
		{")", "(", "round"},
	}
	for _, p := range pairs {
		if strings.HasPrefix(s, p.open) && strings.HasSuffix(s, p.close) && len(s) > len(p.open)+len(p.close) {
			s = strings.TrimSpace(s[len(p.open) : len(s)-len(p.close)])
			shape = p.kind
			break
		}
	}
	// 清理引号
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s), shape
}

func renderMermaidMindmap(lines []string, width int, t Theme) ([]string, bool) {
	root, ok := parseMermaidMindmap(lines)
	if !ok {
		return nil, false
	}
	if width < 20 {
		width = 20
	}

	var out []string
	// 1. 绘制根节点圆角盒（底部中间接出主干 ┬）
	maxRootInner := max(min(width-6, 48), 10)
	rootWrapped := wrapStyledLine(t.BoldFg(t.Accent, root.label), maxRootInner)
	if len(rootWrapped) == 0 {
		rootWrapped = []string{t.BoldFg(t.Accent, "mindmap")}
	}
	maxRW := 0
	for _, rl := range rootWrapped {
		if w := VisibleWidth(rl); w > maxRW {
			maxRW = w
		}
	}
	boxW := maxRW + 4
	trunkCol := min(4, max(boxW/2, 2))
	if len(root.children) == 0 {
		trunkCol = -1
	}

	out = append(out, "  "+t.Fg(t.Accent, "╭"+strings.Repeat("─", boxW-2)+"╮"))
	for _, rl := range rootWrapped {
		pad := boxW - 4 - VisibleWidth(rl)
		leftPad := pad / 2
		rightPad := pad - leftPad
		out = append(out, "  "+t.Fg(t.Accent, "│ ")+strings.Repeat(" ", leftPad)+rl+strings.Repeat(" ", rightPad)+t.Fg(t.Accent, " │"))
	}
	if trunkCol >= 0 {
		leftDash := trunkCol - 1
		rightDash := (boxW - 2) - leftDash - 1
		bot := "╰" + strings.Repeat("─", max(leftDash, 0)) + "┬" + strings.Repeat("─", max(rightDash, 0)) + "╯"
		out = append(out, "  "+t.Fg(t.Accent, bot))
	} else {
		out = append(out, "  "+t.Fg(t.Accent, "╰"+strings.Repeat("─", boxW-2)+"╯"))
		return out, true
	}

	// 2. 分层递归绘制分支与叶子，一级分支轮换强调色
	branchPalette := []diagramRole{roleOperator, roleKeyword, roleWarning, roleSuccess, roleAccent}
	baseIndent := "  " + strings.Repeat(" ", trunkCol)
	for i, child := range root.children {
		isLast := i == len(root.children)-1
		role := branchPalette[i%len(branchPalette)]
		renderMindmapBranch(&out, child, baseIndent, isLast, 1, role, width, t)
	}
	return out, true
}

func renderMindmapBranch(out *[]string, node *mindmapNode, prefix string, isLast bool, depth int, branchRole diagramRole, width int, t Theme) {
	col := roleColor(branchRole, t)
	conn := "├── "
	childGuide := "│   "
	if isLast {
		conn = "└── "
		childGuide = "    "
	}

	labelText := formatMindmapShapeLabel(node, depth)
	firstPrefix := prefix + t.Fg(t.BorderMuted, conn)
	contPrefix := prefix + t.Fg(t.BorderMuted, childGuide)
	if depth == 1 {
		firstPrefix = prefix + t.Fg(col, conn)
		contPrefix = prefix + t.Fg(t.BorderMuted, childGuide)
	}

	availW := max(width-VisibleWidth(firstPrefix), 10)
	var styledLabel string
	switch {
	case depth == 1:
		styledLabel = t.BoldFg(col, labelText)
	case node.shape == "diamond" || node.shape == "circle":
		styledLabel = t.Fg(col, labelText)
	default:
		styledLabel = t.Fg(t.Text, labelText)
	}

	wrapped := wrapStyledLine(styledLabel, availW)
	if len(wrapped) == 0 {
		wrapped = []string{styledLabel}
	}
	for wi, wl := range wrapped {
		if wi == 0 {
			*out = append(*out, ClipToWidth(firstPrefix+wl, width, "…"))
		} else {
			*out = append(*out, ClipToWidth(contPrefix+wl, width, "…"))
		}
	}

	nextPrefix := prefix + t.Fg(t.BorderMuted, childGuide)
	for i, ch := range node.children {
		renderMindmapBranch(out, ch, nextPrefix, i == len(node.children)-1, depth+1, branchRole, width, t)
	}
}

func formatMindmapShapeLabel(node *mindmapNode, depth int) string {
	switch node.shape {
	case "diamond":
		return "◇ " + node.label
	case "circle":
		return "◎ " + node.label
	case "round":
		if depth == 1 {
			return "(" + node.label + ")"
		}
		return node.label
	case "box":
		return "[" + node.label + "]"
	default:
		return node.label
	}
}
