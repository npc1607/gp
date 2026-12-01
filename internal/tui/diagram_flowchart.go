package tui

import (
	"sort"
	"strings"
)

type flowNode struct {
	id         string
	labelLines []string
	shape      string // "box" | "round" | "diamond" | "circle" | "db"
	subgraph   int    // -1 if none
	rank       int
	order      int
	x, y, w, h int
	cx, cy     int
}

type flowEdge struct {
	from     int
	to       int
	label    string
	style    string // "solid" | "dashed" | "thick"
	backEdge bool
}

type flowSubgraph struct {
	id    string
	title string
}

type flowGraph struct {
	dir       string // "TD" | "BT" | "LR" | "RL"
	isState   bool
	nodes     []*flowNode
	edges     []*flowEdge
	subgraphs []flowSubgraph
	nodeIndex map[string]int
}

func parseMermaidFlowchart(lines []string, isState bool) (*flowGraph, bool) {
	g := &flowGraph{
		dir:       "TD",
		isState:   isState,
		nodeIndex: make(map[string]int),
	}

	ensureNode := func(id string, label string, shape string, sg int) int {
		id = strings.TrimSpace(id)
		if id == "" {
			return -1
		}
		if idx, ok := g.nodeIndex[id]; ok {
			n := g.nodes[idx]
			if label != "" && (len(n.labelLines) == 0 || (len(n.labelLines) == 1 && n.labelLines[0] == n.id)) {
				n.labelLines = splitBreakLines(label)
			}
			if shape != "" && n.shape == "box" && shape != "box" {
				n.shape = shape
			}
			if n.subgraph < 0 && sg >= 0 {
				n.subgraph = sg
			}
			return idx
		}
		if label == "" {
			label = id
		}
		if shape == "" {
			shape = "box"
		}
		idx := len(g.nodes)
		g.nodes = append(g.nodes, &flowNode{
			id:         id,
			labelLines: splitBreakLines(label),
			shape:      shape,
			subgraph:   sg,
		})
		g.nodeIndex[id] = idx
		return idx
	}

	// 将原始多行切分为独立语句（支持 ; 分隔，保护引号与括号内 ;）
	var stmts []string
	for _, raw := range lines {
		tr := strings.TrimSpace(raw)
		if tr == "" || strings.HasPrefix(tr, "%%") {
			continue
		}
		stmts = append(stmts, splitFlowStatements(tr)...)
	}

	var sgStack []int
	started := false
	for _, stmt := range stmts {
		trimmed := strings.TrimSpace(stmt)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		lower := strings.ToLower(trimmed)

		if !started {
			if strings.HasPrefix(lower, "flowchart") || strings.HasPrefix(lower, "graph") {
				parts := strings.Fields(trimmed)
				if len(parts) >= 2 {
					d := strings.ToUpper(parts[1])
					switch d {
					case "TD", "TB":
						g.dir = "TD"
					case "BT", "LR", "RL":
						g.dir = d
					}
				}
				started = true
				continue
			}
			if strings.HasPrefix(lower, "statediagram") {
				g.isState = true
				started = true
				continue
			}
			started = true
		}

		// 跳过纯样式指令
		if strings.HasPrefix(lower, "classdef ") || strings.HasPrefix(lower, "class ") ||
			strings.HasPrefix(lower, "style ") || strings.HasPrefix(lower, "linkstyle ") ||
			strings.HasPrefix(lower, "click ") || strings.HasPrefix(lower, "title ") ||
			strings.HasPrefix(lower, "note ") || strings.HasPrefix(lower, "acc") {
			continue
		}
		if strings.HasPrefix(lower, "direction ") {
			d := strings.ToUpper(strings.TrimSpace(trimmed[len("direction "):]))
			switch d {
			case "TD", "TB":
				g.dir = "TD"
			case "BT", "LR", "RL":
				g.dir = d
			}
			continue
		}

		// Subgraph 处理
		if strings.HasPrefix(lower, "subgraph ") || lower == "subgraph" {
			rest := strings.TrimSpace(trimmed[len("subgraph"):])
			sgID, sgTitle := parseSubgraphHeader(rest)
			sgIdx := len(g.subgraphs)
			g.subgraphs = append(g.subgraphs, flowSubgraph{id: sgID, title: sgTitle})
			sgStack = append(sgStack, sgIdx)
			continue
		}
		if lower == "end" {
			if len(sgStack) > 0 {
				sgStack = sgStack[:len(sgStack)-1]
			}
			continue
		}

		curSG := -1
		if len(sgStack) > 0 {
			curSG = sgStack[len(sgStack)-1]
		}

		// stateDiagram-v2: state "标签" as S
		if g.isState && strings.HasPrefix(lower, "state ") {
			rest := strings.TrimSpace(trimmed[len("state "):])
			rest = strings.TrimSuffix(rest, "{")
			rest = strings.TrimSpace(rest)
			if id, alias := splitParticipantAlias(rest); alias != "" {
				label := strings.Trim(id, `"'`)
				ensureNode(alias, label, "round", curSG)
				continue
			}
		}

		// 尝试按边语句解析（支持 A --> B --> C 和 A & B --> C）
		if parsedEdges := parseFlowEdgeChain(trimmed, g.isState); len(parsedEdges) > 0 {
			for _, pe := range parsedEdges {
				for _, srcRaw := range pe.fromTokens {
					srcID, srcLabel, srcShape := parseFlowNodeToken(srcRaw, g.isState, true)
					u := ensureNode(srcID, srcLabel, srcShape, curSG)
					if u < 0 {
						continue
					}
					for _, dstRaw := range pe.toTokens {
						dstID, dstLabel, dstShape := parseFlowNodeToken(dstRaw, g.isState, false)
						v := ensureNode(dstID, dstLabel, dstShape, curSG)
						if v < 0 {
							continue
						}
						g.edges = append(g.edges, &flowEdge{
							from:  u,
							to:    v,
							label: pe.label,
							style: pe.style,
						})
					}
				}
			}
			continue
		}

		// 独立节点声明: A[标签] 或 state 状态名
		id, label, shape := parseFlowNodeToken(trimmed, g.isState, true)
		if id != "" {
			ensureNode(id, label, shape, curSG)
		}
	}

	if len(g.nodes) == 0 {
		return nil, false
	}
	return g, true
}

func splitFlowStatements(line string) []string {
	var out []string
	var cur strings.Builder
	inQuote := byte(0)
	bracketDepth := 0
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			cur.WriteByte(ch)
			if ch == inQuote && (i == 0 || line[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			cur.WriteByte(ch)
			continue
		}
		switch ch {
		case '[', '(', '{':
			bracketDepth++
		case ']', ')', '}':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ';':
			if bracketDepth == 0 {
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseSubgraphHeader(rest string) (id, title string) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "group", ""
	}
	// subgraph id [Title]
	if lb := strings.IndexByte(rest, '['); lb > 0 && strings.HasSuffix(rest, "]") {
		id = strings.TrimSpace(rest[:lb])
		title = strings.Trim(strings.TrimSpace(rest[lb+1:len(rest)-1]), `"'`)
		return id, title
	}
	title = strings.Trim(rest, `"'`)
	return title, title
}

func splitBreakLines(s string) []string {
	s = strings.ReplaceAll(s, "<br/>", "\n")
	s = strings.ReplaceAll(s, "<br />", "\n")
	s = strings.ReplaceAll(s, "<br>", "\n")
	parts := strings.Split(s, "\n")
	var out []string
	for _, p := range parts {
		tr := strings.TrimSpace(p)
		if tr != "" {
			out = append(out, tr)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

type parsedFlowEdge struct {
	fromTokens []string
	toTokens   []string
	label      string
	style      string
}

func parseFlowEdgeChain(stmt string, isState bool) []parsedFlowEdge {
	// stateDiagram-v2 末尾冒号标签: A --> B : label
	trailingLabel := ""
	work := stmt
	if isState {
		if colonIdx := findTopLevelChar(work, ':'); colonIdx > 0 {
			trailingLabel = strings.TrimSpace(work[colonIdx+1:])
			work = strings.TrimSpace(work[:colonIdx])
		}
	}

	type edgeSeg struct {
		pos   int
		end   int
		label string
		style string
	}

	var segs []edgeSeg
	i := 0
	inQuote := byte(0)
	depth := 0
	for i < len(work) {
		ch := work[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || work[i-1] != '\\') {
				inQuote = 0
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			i++
			continue
		}
		if ch == '[' || ch == '(' || ch == '{' {
			depth++
			i++
			continue
		}
		if ch == ']' || ch == ')' || ch == '}' {
			if depth > 0 {
				depth--
			}
			i++
			continue
		}
		if depth == 0 {
			if end, lbl, st, ok := matchFlowConnectorAt(work, i); ok {
				segs = append(segs, edgeSeg{pos: i, end: end, label: lbl, style: st})
				i = end
				continue
			}
		}
		i++
	}

	if len(segs) == 0 {
		return nil
	}

	nodeChunks := make([]string, 0, len(segs)+1)
	prev := 0
	for _, seg := range segs {
		nodeChunks = append(nodeChunks, strings.TrimSpace(work[prev:seg.pos]))
		prev = seg.end
	}
	nodeChunks = append(nodeChunks, strings.TrimSpace(work[prev:]))

	var edges []parsedFlowEdge
	for idx, seg := range segs {
		froms := splitAmpersandNodes(nodeChunks[idx])
		tos := splitAmpersandNodes(nodeChunks[idx+1])
		lbl := seg.label
		if lbl == "" && idx == len(segs)-1 {
			lbl = trailingLabel
		}
		edges = append(edges, parsedFlowEdge{
			fromTokens: froms,
			toTokens:   tos,
			label:      lbl,
			style:      seg.style,
		})
	}
	return edges
}

func findTopLevelChar(s string, target byte) int {
	inQuote := byte(0)
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || s[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			continue
		}
		if ch == '[' || ch == '(' || ch == '{' {
			depth++
			continue
		}
		if ch == ']' || ch == ')' || ch == '}' {
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && ch == target {
			return i
		}
	}
	return -1
}

func splitAmpersandNodes(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := byte(0)
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote != 0 {
			cur.WriteByte(ch)
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuote = ch
			cur.WriteByte(ch)
			continue
		}
		if ch == '[' || ch == '(' || ch == '{' {
			depth++
		} else if ch == ']' || ch == ')' || ch == '}' {
			if depth > 0 {
				depth--
			}
		} else if ch == '&' && depth == 0 {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if tr := strings.TrimSpace(cur.String()); tr != "" {
		out = append(out, tr)
	}
	return out
}

func matchFlowConnectorAt(s string, pos int) (end int, label string, style string, ok bool) {
	sub := s[pos:]
	// 支持无标签连接符: -.-> / ==> / --> / <--> / --- / -.- / ===
	prefixes := []struct {
		tok   string
		style string
	}{
		{"<-->", "solid"},
		{"-.->", "dashed"},
		{"==>", "thick"},
		{"-->", "solid"},
		{"---", "solid"},
		{"-.-", "dashed"},
		{"===", "thick"},
		{"->", "solid"},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(sub, p.tok) {
			endIdx := pos + len(p.tok)
			// 检测紧随其后的 |label|
			rest := strings.TrimLeft(s[endIdx:], " \t")
			if strings.HasPrefix(rest, "|") {
				if closePipe := strings.IndexByte(rest[1:], '|'); closePipe >= 0 {
					lbl := strings.TrimSpace(rest[1 : 1+closePipe])
					lbl = strings.Trim(lbl, `"'`)
					consumed := len(s[endIdx:]) - len(rest) + 1 + closePipe + 1
					return endIdx + consumed, lbl, p.style, true
				}
			}
			return endIdx, "", p.style, true
		}
	}

	// 内嵌文字连接符: -- text --> / -. text .-> / == text ==>
	inlineForms := []struct {
		open, close, style string
	}{
		{"-- ", " -->", "solid"},
		{"-. ", " .->", "dashed"},
		{"== ", " ==>", "thick"},
		{"-- ", " ---", "solid"},
	}
	for _, f := range inlineForms {
		if strings.HasPrefix(sub, f.open) {
			if closeIdx := strings.Index(sub[len(f.open):], f.close); closeIdx >= 0 && closeIdx < 60 {
				lbl := strings.TrimSpace(sub[len(f.open) : len(f.open)+closeIdx])
				lbl = strings.Trim(lbl, `"'`)
				return pos + len(f.open) + closeIdx + len(f.close), lbl, f.style, true
			}
		}
	}
	return 0, "", "", false
}

func parseFlowNodeToken(raw string, isState bool, isSource bool) (id, label, shape string) {
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return "", "", ""
	}
	if idx := strings.Index(tok, ":::"); idx > 0 {
		tok = strings.TrimSpace(tok[:idx])
	}
	if isState && tok == "[*]" {
		if isSource {
			return "__start__", "◉ 开始", "circle"
		}
		return "__end__", "◎ 结束", "circle"
	}

	wrappers := []struct {
		open, close, shape string
	}{
		{"((", "))", "circle"},
		{"([", "])", "round"},
		{"[(", ")]", "db"},
		{"[[", "]]", "box"},
		{"{{", "}}", "diamond"},
		{"[/", "/]", "round"},
		{"[\\", "\\]", "round"},
		{"[", "]", "box"},
		{"(", ")", "round"},
		{"{", "}", "diamond"},
	}

	// 在最早出现的左括号处切分 nodeID
	firstOpen := len(tok)
	for _, b := range []byte{'[', '(', '{'} {
		if idx := strings.IndexByte(tok, b); idx >= 0 && idx < firstOpen {
			firstOpen = idx
		}
	}
	if firstOpen == len(tok) {
		cleanID := strings.Trim(tok, `"'`)
		s := "box"
		if isState {
			s = "round"
		}
		return cleanID, cleanID, s
	}

	id = strings.TrimSpace(tok[:firstOpen])
	rest := strings.TrimSpace(tok[firstOpen:])
	for _, w := range wrappers {
		if strings.HasPrefix(rest, w.open) && strings.HasSuffix(rest, w.close) && len(rest) >= len(w.open)+len(w.close) {
			inner := strings.TrimSpace(rest[len(w.open) : len(rest)-len(w.close)])
			inner = strings.Trim(inner, `"'`)
			return id, inner, w.shape
		}
	}
	return id, id, "box"
}

func (g *flowGraph) assignRanksAndOrder() int {
	n := len(g.nodes)
	adj := make([][]int, n)
	for ei, e := range g.edges {
		adj[e.from] = append(adj[e.from], ei)
	}

	// 1. DFS 标记回边以消除环路
	state := make([]int, n) // 0=unvisited, 1=visiting, 2=done
	var dfs func(u int)
	dfs = func(u int) {
		state[u] = 1
		for _, ei := range adj[u] {
			v := g.edges[ei].to
			if state[v] == 1 {
				g.edges[ei].backEdge = true
				continue
			}
			if state[v] == 0 {
				dfs(v)
			}
		}
		state[u] = 2
	}

	indeg := make([]int, n)
	for _, e := range g.edges {
		indeg[e.to]++
	}
	for i := 0; i < n; i++ {
		if indeg[i] == 0 && state[i] == 0 {
			dfs(i)
		}
	}
	for i := 0; i < n; i++ {
		if state[i] == 0 {
			dfs(i)
		}
	}

	// 2. 基于 DAG 边计算最长拓扑深度 rank
	dagIndeg := make([]int, n)
	dagOut := make([][]int, n)
	for _, e := range g.edges {
		if e.backEdge {
			continue
		}
		dagOut[e.from] = append(dagOut[e.from], e.to)
		dagIndeg[e.to]++
	}

	var queue []int
	for i := 0; i < n; i++ {
		if dagIndeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range dagOut[u] {
			if g.nodes[u].rank+1 > g.nodes[v].rank {
				g.nodes[v].rank = g.nodes[u].rank + 1
			}
			dagIndeg[v]--
			if dagIndeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}

	maxRank := 0
	for _, nd := range g.nodes {
		if nd.rank > maxRank {
			maxRank = nd.rank
		}
	}
	if g.dir == "BT" || g.dir == "RL" {
		for _, nd := range g.nodes {
			nd.rank = maxRank - nd.rank
		}
	}

	// 3. 层内重心法排序减少交叉
	ranks := make([][]int, maxRank+1)
	for i, nd := range g.nodes {
		ranks[nd.rank] = append(ranks[nd.rank], i)
	}
	for r := range ranks {
		for idx, id := range ranks[r] {
			g.nodes[id].order = idx
		}
	}
	parents := make([][]int, n)
	for _, e := range g.edges {
		if !e.backEdge {
			parents[e.to] = append(parents[e.to], e.from)
		}
	}
	for sweep := 0; sweep < 2; sweep++ {
		for r := 0; r <= maxRank; r++ {
			sort.SliceStable(ranks[r], func(a, b int) bool {
				na, nb := g.nodes[ranks[r][a]], g.nodes[ranks[r][b]]
				oa, ob := avgParentOrder(ranks[r][a], parents, g.nodes), avgParentOrder(ranks[r][b], parents, g.nodes)
				if absFloat(oa-ob) > 0.25 {
					return oa < ob
				}
				if na.subgraph != nb.subgraph {
					return na.subgraph < nb.subgraph
				}
				return oa < ob
			})
			for idx, id := range ranks[r] {
				g.nodes[id].order = idx
			}
		}
	}
	return maxRank + 1
}

func absFloat(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func avgParentOrder(nodeID int, parents [][]int, nodes []*flowNode) float64 {
	ps := parents[nodeID]
	if len(ps) == 0 {
		return float64(nodes[nodeID].order)
	}
	sum := 0
	for _, p := range ps {
		sum += nodes[p].order
	}
	return float64(sum) / float64(len(ps))
}

func renderMermaidFlowchart(lines []string, width int, isState bool, t Theme) ([]string, string, bool) {
	g, ok := parseMermaidFlowchart(lines, isState)
	if !ok {
		return nil, "", false
	}
	if width < 24 {
		width = 24
	}
	numRanks := g.assignRanksAndOrder()
	usableW := max(width-2, 22)

	// 计算节点尺寸
	maxNodeW := max(min(usableW/2, 42), 14)
	if len(g.nodes) == 1 {
		maxNodeW = max(usableW-6, 14)
	}
	for _, nd := range g.nodes {
		var wrapped []string
		for _, ln := range nd.labelLines {
			wrapped = append(wrapped, wrapPlainText(ln, maxNodeW-4)...)
		}
		if len(wrapped) == 0 {
			wrapped = []string{nd.id}
		}
		nd.labelLines = wrapped
		mw := 4
		for _, ln := range wrapped {
			mw = max(mw, VisibleWidth(ln))
		}
		pad := 4
		if nd.shape == "diamond" {
			pad = 6
		}
		nd.w = min(mw+pad, maxNodeW)
		if nd.w < 6 {
			nd.w = 6
		}
		nd.h = len(wrapped) + 2
	}

	tag := "flowchart"
	if g.isState {
		tag = "state"
	}

	// 若要求横向 LR/RL，先测算总宽度决定直接横排还是自动降向为 TD
	if g.dir == "LR" || g.dir == "RL" {
		if out, fits := g.renderHorizontal(numRanks, usableW, width, t); fits {
			return out, tag, true
		}
		tag += " · LR→TD"
	}

	out := g.renderVertical(numRanks, usableW, width, t)
	return out, tag, true
}

func (g *flowGraph) renderHorizontal(numRanks, usableW, fullWidth int, t Theme) ([]string, bool) {
	ranks := make([][]int, numRanks)
	for i, nd := range g.nodes {
		ranks[nd.rank] = append(ranks[nd.rank], i)
	}
	for r := range ranks {
		sort.SliceStable(ranks[r], func(a, b int) bool { return g.nodes[ranks[r][a]].order < g.nodes[ranks[r][b]].order })
	}

	colW := make([]int, numRanks)
	colGap := make([]int, max(numRanks-1, 0))
	for r := 0; r < numRanks; r++ {
		for _, id := range ranks[r] {
			colW[r] = max(colW[r], g.nodes[id].w)
		}
		if r < numRanks-1 {
			colGap[r] = 5
		}
	}
	for _, e := range g.edges {
		if e.backEdge {
			continue
		}
		r1, r2 := g.nodes[e.from].rank, g.nodes[e.to].rank
		if r2 == r1+1 && e.label != "" {
			want := min(VisibleWidth(e.label)+8, 28)
			if want > colGap[r1] {
				colGap[r1] = want
			}
		}
	}
	outCount := make([]int, len(g.nodes))
	inCount := make([]int, len(g.nodes))
	for _, e := range g.edges {
		if !e.backEdge {
			outCount[e.from]++
			inCount[e.to]++
		}
	}
	// 同层多条错行边预留水平走廊宽度避免垂直线挤在一起
	for r := 0; r < numRanks-1; r++ {
		bentCount := 0
		for _, e := range g.edges {
			if !e.backEdge && g.nodes[e.from].rank == r && g.nodes[e.to].rank == r+1 {
				bentCount++
			}
		}
		if bentCount > 1 && colGap[r] < 4+bentCount*2 {
			colGap[r] = 4 + bentCount*2
		}
	}

	totalW := 2
	for r := 0; r < numRanks; r++ {
		totalW += colW[r]
		if r < numRanks-1 {
			totalW += colGap[r]
		}
	}
	if totalW > usableW {
		return nil, false
	}

	// 计算每列与每行坐标
	colX := make([]int, numRanks)
	cx := 1
	for r := 0; r < numRanks; r++ {
		colX[r] = cx
		cx += colW[r]
		if r < numRanks-1 {
			cx += colGap[r]
		}
	}

	hasBack := false
	for _, e := range g.edges {
		if e.backEdge {
			hasBack = true
			break
		}
	}

	topY := 1
	if len(g.subgraphs) > 0 {
		topY = 2
	}
	maxColH := 0
	for r := 0; r < numRanks; r++ {
		y := topY
		for _, id := range ranks[r] {
			nd := g.nodes[id]
			nd.x = colX[r] + (colW[r]-nd.w)/2
			nd.y = y
			nd.cx = nd.x + nd.w/2
			nd.cy = nd.y + nd.h/2
			y += nd.h + 2
		}
		if y > maxColH {
			maxColH = y
		}
	}

	canvasH := maxColH + 1
	if hasBack {
		canvasH += 3
	}
	canvas := newDiagramCanvas(totalW, canvasH)

	// 先画边与走廊，再画节点覆盖连接端点
	hTrack := make(map[int]int)
	for _, e := range g.edges {
		u, v := g.nodes[e.from], g.nodes[e.to]
		role := edgeRole(e.style)
		if e.backEdge {
			laneY := canvasH - 2
			sx, sy := u.cx, u.y+u.h-1
			tx, ty := v.cx, v.y+v.h-1
			canvas.drawVLine(sx, sy, laneY, role)
			canvas.drawHLine(sx, tx, laneY, role)
			canvas.drawVLine(tx, ty+1, laneY, role)
			canvas.setRune(tx, ty+1, '▲', role, false)
			if e.label != "" {
				canvas.drawCenteredText(min(sx, tx)+1, max(sx, tx)-1, laneY-1, e.label, roleText, false)
			}
			continue
		}

		x1 := u.x + u.w
		x2 := v.x - 1
		if x2 < x1 {
			continue
		}
		if u.cy == v.cy {
			drawFlowHSeg(canvas, x1, x2-1, u.cy, e.style, role)
			canvas.setRune(x2, v.cy, '▶', role, false)
			if e.label != "" {
				canvas.drawCenteredText(x1, x2-1, max(u.cy-1, 0), e.label, roleText, false)
			}
		} else {
			span := x2 - x1
			track := hTrack[u.rank]
			hTrack[u.rank] = track + 1

			fanOut := outCount[e.from] > 1 && inCount[e.to] <= 1
			var midX int
			if fanOut {
				// 扇出：拐点靠近源侧，标签放在各目标独立行 v.cy-1，避免同源多边标签互相覆盖
				midX = clampInt(x1+2+(track*2)%max(span/2, 1), x1+1, max(x2-2, x1+1))
			} else {
				// 扇入或单边：拐点靠近目标侧或居中，标签放在源独立行 u.cy-1
				midX = clampInt(x2-2-(track*2)%max(span/2, 1), min(x1+1, x2-1), max(x2-1, x1+1))
			}

			drawFlowHSeg(canvas, x1, midX, u.cy, e.style, role)
			canvas.drawVLine(midX, u.cy, v.cy, role)
			drawFlowHSeg(canvas, midX, x2-1, v.cy, e.style, role)
			canvas.setRune(x2, v.cy, '▶', role, false)
			if e.label != "" {
				if fanOut {
					canvas.drawCenteredText(midX+1, x2-1, max(v.cy-1, 0), e.label, roleText, false)
				} else {
					canvas.drawCenteredText(x1, max(midX-1, x1), max(u.cy-1, 0), e.label, roleText, false)
				}
			}
		}
	}

	g.drawAllNodes(canvas)
	g.drawSubgraphFrames(canvas)
	rendered := canvas.renderLines(fullWidth, t)
	out := make([]string, len(rendered))
	for i, l := range rendered {
		out[i] = ClipToWidth(" "+l, fullWidth, "…")
	}
	return out, true
}

func (g *flowGraph) renderVertical(numRanks, usableW, fullWidth int, t Theme) []string {
	ranks := make([][]int, numRanks)
	for i, nd := range g.nodes {
		ranks[nd.rank] = append(ranks[nd.rank], i)
	}
	for r := range ranks {
		sort.SliceStable(ranks[r], func(a, b int) bool { return g.nodes[ranks[r][a]].order < g.nodes[ranks[r][b]].order })
	}

	backCount := 0
	for _, e := range g.edges {
		if e.backEdge {
			backCount++
		}
	}
	rightChannelW := 0
	if backCount > 0 {
		rightChannelW = min(backCount*3+6, max(usableW/4, 8))
	}
	bodyW := max(usableW-rightChannelW, 18)

	// 先确定每个 rank 的水平节点排列与高度
	rankRows := make([]int, numRanks)
	rankY := make([]int, numRanks)
	curY := 1
	if len(g.subgraphs) > 0 {
		curY = 2
	}

	spineX := bodyW / 2
	for r := 0; r < numRanks; r++ {
		ids := ranks[r]
		gap := 3
		rowW := 0
		maxH := 3
		for idx, id := range ids {
			if idx > 0 {
				rowW += gap
			}
			rowW += g.nodes[id].w
			if g.nodes[id].h > maxH {
				maxH = g.nodes[id].h
			}
		}
		if rowW > bodyW && len(ids) > 1 {
			gap = 1
			rowW = 0
			for idx, id := range ids {
				if idx > 0 {
					rowW += gap
				}
				rowW += g.nodes[id].w
			}
		}

		// 单节点层统一对齐中轴 spineX（消除奇偶宽度差导致的 1 列小拐弯）；多层则居中或折行
		if len(ids) == 1 {
			nd := g.nodes[ids[0]]
			nd.x = clampInt(spineX-nd.w/2, 1, max(bodyW-nd.w, 1))
			nd.y = curY
			if spineX > nd.x && spineX < nd.x+nd.w-1 {
				nd.cx = spineX
			} else {
				nd.cx = nd.x + nd.w/2
			}
			nd.cy = nd.y + nd.h/2
			rankRows[r] = maxH
		} else if rowW <= bodyW {
			startX := max((bodyW-rowW)/2, 1)
			xCursor := startX
			for _, id := range ids {
				nd := g.nodes[id]
				nd.x = xCursor
				nd.y = curY
				nd.cx = nd.x + nd.w/2
				nd.cy = nd.y + nd.h/2
				xCursor += nd.w + gap
			}
			rankRows[r] = maxH
		} else {
			subY := curY
			xCursor := 1
			lineMaxH := 3
			for _, id := range ids {
				nd := g.nodes[id]
				if xCursor > 1 && xCursor+nd.w > bodyW {
					subY += lineMaxH + 1
					xCursor = 1
					lineMaxH = 3
				}
				nd.x = xCursor
				nd.y = subY
				nd.cx = nd.x + nd.w/2
				nd.cy = nd.y + nd.h/2
				xCursor += nd.w + 2
				if nd.h > lineMaxH {
					lineMaxH = nd.h
				}
			}
			rankRows[r] = (subY - curY) + lineMaxH
		}
		rankY[r] = curY

		// 计算到下一层的走廊高度
		corridorH := 3
		bentCount := 0
		hasLabel := false
		for _, e := range g.edges {
			if e.backEdge {
				continue
			}
			u, v := g.nodes[e.from], g.nodes[e.to]
			if u.rank == r {
				straight := u.cx == v.cx || (absInt(u.cx-v.cx) <= 1 && u.cx > v.x && u.cx < v.x+v.w-1)
				if !straight {
					bentCount++
				}
				if e.label != "" {
					hasLabel = true
				}
			}
		}
		if bentCount > 0 {
			corridorH = min(3+bentCount/3, 5)
		} else if !hasLabel {
			corridorH = 2
		}
		if r < numRanks-1 {
			curY += rankRows[r] + corridorH
		} else {
			curY += rankRows[r] + 1
		}
	}

	canvasW := usableW
	canvasH := curY + 1
	canvas := newDiagramCanvas(canvasW, canvasH)

	// 找到主图最右侧边界用于回边外环通道
	maxRight := 0
	for _, nd := range g.nodes {
		if nd.x+nd.w > maxRight {
			maxRight = nd.x + nd.w
		}
	}

	// 1. 绘制正向边（严格把横线放在无节点的走廊内，跨层边通过空隙通道绕开中间层节点）
	bendTrack := 0
	skipTrack := 0
	for _, e := range g.edges {
		if e.backEdge {
			continue
		}
		u, v := g.nodes[e.from], g.nodes[e.to]
		role := edgeRole(e.style)
		y1 := u.y + u.h
		y2 := v.y - 1
		if y2 < y1 {
			continue
		}

		// 跨多层的边：寻找不穿过任何中间层节点的空隙列 clearX，横线只在 u 的出口走廊与 v 的入口走廊走
		if v.rank > u.rank+1 {
			clearX := findClearVerticalColumn(u, v, ranks, g.nodes, maxRight, canvasW, skipTrack)
			skipTrack++

			exitY := rankY[u.rank] + rankRows[u.rank]
			if exitY < y1 {
				exitY = y1
			}
			if exitY > y2-1 {
				exitY = y1
			}
			entryY := max(y2-1, exitY)

			if clearX == u.cx && clearX == v.cx {
				drawFlowVSeg(canvas, u.cx, y1, y2-1, e.style, role)
				canvas.setRune(v.cx, y2, '▼', role, false)
			} else {
				if exitY > y1 {
					drawFlowVSeg(canvas, u.cx, y1, exitY, e.style, role)
				} else if e.style != "dashed" {
					canvas.addMask(u.cx, exitY, maskUp, role)
				}
				if clearX != u.cx {
					drawFlowHSeg(canvas, u.cx, clearX, exitY, e.style, role)
				}
				if entryY > exitY {
					drawFlowVSeg(canvas, clearX, exitY, entryY, e.style, role)
				}
				if clearX != v.cx {
					drawFlowHSeg(canvas, clearX, v.cx, entryY, e.style, role)
				}
				if entryY < y2-1 {
					drawFlowVSeg(canvas, v.cx, entryY, y2-1, e.style, role)
				} else if e.style != "dashed" {
					canvas.addMask(v.cx, entryY, maskDown, role)
				}
				canvas.setRune(v.cx, y2, '▼', role, false)
			}
			if e.label != "" {
				canvas.drawCenteredText(min(clearX, v.cx), max(clearX, v.cx), max(entryY-1, y1), e.label, roleText, false)
			}
			continue
		}

		straight := u.cx == v.cx || (absInt(u.cx-v.cx) <= 1 && u.cx > v.x && u.cx < v.x+v.w-1)
		if straight {
			drawFlowVSeg(canvas, u.cx, y1, y2-1, e.style, role)
			canvas.setRune(u.cx, y2, '▼', role, false)
			if e.label != "" {
				canvas.drawText(min(u.cx+2, canvasW-2), y1, ClipToWidth(e.label, max(canvasW-u.cx-3, 4), "…"), roleText, false)
			}
		} else {
			span := y2 - y1
			midY := y1
			if span >= 2 {
				midY = y1 + 1 + (bendTrack % max(span-1, 1))
			}
			bendTrack++
			if midY > y1 {
				drawFlowVSeg(canvas, u.cx, y1, midY, e.style, role)
			} else if e.style != "dashed" {
				canvas.addMask(u.cx, midY, maskUp, role)
			}
			drawFlowHSeg(canvas, u.cx, v.cx, midY, e.style, role)
			if midY < y2-1 {
				drawFlowVSeg(canvas, v.cx, midY, y2-1, e.style, role)
			} else if e.style != "dashed" {
				canvas.addMask(v.cx, midY, maskDown, role)
			}
			canvas.setRune(v.cx, y2, '▼', role, false)
			if e.label != "" {
				canvas.drawCenteredText(min(u.cx, v.cx), max(u.cx, v.cx), max(midY-1, y1), e.label, roleText, false)
			}
		}
	}

	// 2. 绘制回边（统一走右侧外环走廊，避免贯穿节点正文）
	backIdx := 0
	for _, e := range g.edges {
		if !e.backEdge {
			continue
		}
		u, v := g.nodes[e.from], g.nodes[e.to]
		role := roleWarning
		laneX := min(maxRight+2+backIdx*3, canvasW-2)
		backIdx++
		if laneX <= u.x+u.w {
			laneX = min(u.x+u.w+1, canvasW-1)
		}

		// 从源节点右侧出线
		ux := u.x + u.w
		vx := v.x + v.w
		if ux < laneX {
			canvas.drawHLine(ux, laneX, u.cy, role)
		}
		canvas.drawVLine(laneX, u.cy, v.cy, role)
		if vx < laneX {
			canvas.drawHLine(vx+1, laneX, v.cy, role)
			canvas.setRune(vx, v.cy, '◀', role, false)
		}
		if e.label != "" && laneX+1 < canvasW {
			midY := (u.cy + v.cy) / 2
			canvas.drawText(laneX+1, midY, ClipToWidth(e.label, max(canvasW-laneX-2, 3), "…"), roleWarning, false)
		}
	}

	// 3. 绘制节点（最后盖上去保证端点衔接干净）和子图外框
	g.drawAllNodes(canvas)
	g.drawSubgraphFrames(canvas)

	rendered := canvas.renderLines(fullWidth, t)
	out := make([]string, len(rendered))
	for i, l := range rendered {
		out[i] = ClipToWidth(" "+l, fullWidth, "…")
	}
	return out
}

func (g *flowGraph) drawAllNodes(canvas *diagramCanvas) {
	for _, nd := range g.nodes {
		for ny := nd.y; ny < nd.y+nd.h; ny++ {
			for nx := nd.x; nx < nd.x+nd.w; nx++ {
				if canvas.inBounds(nx, ny) {
					canvas.clearWideAt(nx, ny)
					canvas.cells[ny][nx] = diagramCell{}
				}
			}
		}
		borderRole := roleAccent
		textRole := roleText
		rounded := nd.shape == "round" || nd.shape == "circle"
		if nd.shape == "diamond" {
			borderRole = roleWarning
			textRole = roleWarning
		} else if nd.shape == "circle" {
			borderRole = roleOperator
			textRole = roleOperator
		} else if nd.shape == "db" {
			borderRole = roleKeyword
		}
		canvas.drawBox(nd.x, nd.y, nd.w, nd.h, nd.labelLines, rounded, borderRole, textRole, nd.shape == "diamond" || nd.shape == "circle")
		if nd.shape == "diamond" {
			canvas.setRune(nd.x, nd.cy, '◇', borderRole, false)
			canvas.setRune(nd.x+nd.w-1, nd.cy, '◇', borderRole, false)
		}
	}
}

func (g *flowGraph) drawSubgraphFrames(canvas *diagramCanvas) {
	for sgIdx, sg := range g.subgraphs {
		minX, minY := 1<<30, 1<<30
		maxX, maxY := -1, -1
		for _, nd := range g.nodes {
			if nd.subgraph != sgIdx {
				continue
			}
			minX = min(minX, nd.x)
			minY = min(minY, nd.y)
			maxX = max(maxX, nd.x+nd.w-1)
			maxY = max(maxY, nd.y+nd.h-1)
		}
		if maxX < 0 {
			continue
		}
		x1 := max(minX-1, 0)
		y1 := max(minY-1, 0)
		x2 := min(maxX+1, canvas.width-1)
		y2 := min(maxY+1, canvas.height-1)
		if x2-x1 < 4 || y2-y1 < 2 {
			continue
		}
		if sg.title != "" {
			canvas.drawTextIfEmpty(x1+2, y1, ClipToWidth("["+sg.title+"]", max(x2-x1-3, 3), "…"), roleMuted, true)
		}
		canvas.drawDashedHLineIfEmpty(x1+1, x2-1, y1, roleBorder)
		canvas.drawDashedHLineIfEmpty(x1+1, x2-1, y2, roleBorder)
		canvas.drawDashedVLineIfEmpty(x1, y1+1, y2-1, roleBorder)
		canvas.drawDashedVLineIfEmpty(x2, y1+1, y2-1, roleBorder)
		canvas.setRuneIfEmpty(x1, y1, '╭', roleBorder, false)
		canvas.setRuneIfEmpty(x2, y1, '╮', roleBorder, false)
		canvas.setRuneIfEmpty(x1, y2, '╰', roleBorder, false)
		canvas.setRuneIfEmpty(x2, y2, '╯', roleBorder, false)
	}
}

func findClearVerticalColumn(u, v *flowNode, ranks [][]int, nodes []*flowNode, maxRight, canvasW, track int) int {
	isClear := func(x int) bool {
		if x < 1 || x >= canvasW-1 {
			return false
		}
		for r := u.rank + 1; r < v.rank; r++ {
			for _, id := range ranks[r] {
				nd := nodes[id]
				if x >= nd.x-1 && x <= nd.x+nd.w {
					return false
				}
			}
		}
		return true
	}

	if isClear(u.cx) {
		return u.cx
	}
	if isClear(v.cx) {
		return v.cx
	}

	// 尝试中间层节点之间的水平间隙中点
	var candidates []int
	for r := u.rank + 1; r < v.rank; r++ {
		ids := ranks[r]
		if len(ids) > 0 {
			candidates = append(candidates, nodes[ids[0]].x-2)
			for i := 0; i < len(ids)-1; i++ {
				leftEnd := nodes[ids[i]].x + nodes[ids[i]].w
				rightStart := nodes[ids[i+1]].x
				if rightStart-leftEnd >= 2 {
					candidates = append(candidates, (leftEnd+rightStart)/2)
				}
			}
			last := nodes[ids[len(ids)-1]]
			candidates = append(candidates, last.x+last.w+1)
		}
	}
	midRef := (u.cx + v.cx) / 2
	sort.SliceStable(candidates, func(i, j int) bool {
		return absInt(candidates[i]-midRef) < absInt(candidates[j]-midRef)
	})
	offset := track % max(len(candidates), 1)
	for i := 0; i < len(candidates); i++ {
		cand := candidates[(i+offset)%len(candidates)]
		if isClear(cand) {
			return cand
		}
	}
	return clampInt(maxRight+1+(track%3)*2, 1, max(canvasW-2, 1))
}

func edgeRole(style string) diagramRole {
	switch style {
	case "dashed":
		return roleMuted
	case "thick":
		return roleAccent
	default:
		return roleOperator
	}
}

func drawFlowHSeg(c *diagramCanvas, x1, x2, y int, style string, role diagramRole) {
	if style == "dashed" {
		c.drawDashedHLine(x1, x2, y, role)
		return
	}
	c.drawHLine(x1, x2, y, role)
}

func drawFlowVSeg(c *diagramCanvas, x, y1, y2 int, style string, role diagramRole) {
	if style == "dashed" {
		c.drawDashedVLine(x, y1, y2, role)
		return
	}
	c.drawVLine(x, y1, y2, role)
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
