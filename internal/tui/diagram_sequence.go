package tui

import (
	"fmt"
	"strings"
)

type seqParticipant struct {
	id    string
	alias string
	actor bool
}

type seqEventKind uint8

const (
	seqMsg seqEventKind = iota
	seqNote
	seqBlockStart
	seqBlockMid
	seqBlockEnd
)

type seqEvent struct {
	kind      seqEventKind
	from      int
	to        int
	label     string
	dashed    bool
	failed    bool
	notePlace string // "over" | "left" | "right"
	blockKind string // "loop" | "alt" | "else" | "opt" | "par" | "and"
}

type seqDiagram struct {
	title        string
	autonumber   bool
	participants []seqParticipant
	events       []seqEvent
}

func parseMermaidSequence(lines []string) (*seqDiagram, bool) {
	d := &seqDiagram{}
	idToIdx := make(map[string]int)

	ensureParticipant := func(rawID string, alias string, actor bool) int {
		id := strings.TrimSpace(rawID)
		id = strings.TrimLeft(id, "+-")
		id = strings.TrimSpace(id)
		if id == "" {
			return -1
		}
		if idx, ok := idToIdx[id]; ok {
			if alias != "" {
				d.participants[idx].alias = alias
			}
			if actor {
				d.participants[idx].actor = true
			}
			return idx
		}
		disp := id
		if alias != "" {
			disp = alias
		}
		idx := len(d.participants)
		d.participants = append(d.participants, seqParticipant{id: id, alias: disp, actor: actor})
		idToIdx[id] = idx
		return idx
	}

	started := false
	msgNum := 0
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if !started {
			if lower == "sequencediagram" || strings.HasPrefix(lower, "sequencediagram ") {
				started = true
				continue
			}
			started = true
		}

		if lower == "autonumber" {
			d.autonumber = true
			continue
		}
		if strings.HasPrefix(lower, "title ") || strings.HasPrefix(lower, "title:") {
			d.title = strings.TrimSpace(strings.TrimPrefix(trimmed[5:], ":"))
			continue
		}
		if strings.HasPrefix(lower, "activate ") || strings.HasPrefix(lower, "deactivate ") ||
			strings.HasPrefix(lower, "box ") || lower == "box" || strings.HasPrefix(lower, "link ") {
			continue
		}

		// 参与者声明
		if strings.HasPrefix(lower, "participant ") || strings.HasPrefix(lower, "actor ") {
			isActor := strings.HasPrefix(lower, "actor ")
			rest := strings.TrimSpace(trimmed[len("participant "):])
			if isActor {
				rest = strings.TrimSpace(trimmed[len("actor "):])
			}
			id, alias := splitParticipantAlias(rest)
			ensureParticipant(id, alias, isActor)
			continue
		}

		// 控制块
		if kind, rest, ok := parseSeqBlockOpen(trimmed); ok {
			d.events = append(d.events, seqEvent{kind: seqBlockStart, blockKind: kind, label: rest})
			continue
		}
		if kind, rest, ok := parseSeqBlockMid(trimmed); ok {
			d.events = append(d.events, seqEvent{kind: seqBlockMid, blockKind: kind, label: rest})
			continue
		}
		if lower == "end" {
			d.events = append(d.events, seqEvent{kind: seqBlockEnd})
			continue
		}

		// 注释
		if strings.HasPrefix(lower, "note ") {
			if ev, ok := parseSeqNote(trimmed, ensureParticipant); ok {
				d.events = append(d.events, ev)
			}
			continue
		}

		// 消息箭头
		if ev, ok := parseSeqMessage(trimmed, ensureParticipant); ok {
			if d.autonumber {
				msgNum++
				if ev.label != "" {
					ev.label = fmt.Sprintf("%d. %s", msgNum, ev.label)
				} else {
					ev.label = fmt.Sprintf("%d.", msgNum)
				}
			}
			d.events = append(d.events, ev)
			continue
		}
	}

	if len(d.participants) == 0 {
		return nil, false
	}
	return d, true
}

func splitParticipantAlias(rest string) (id, alias string) {
	// 大小写不敏感查找 " as "
	lower := strings.ToLower(rest)
	if idx := strings.Index(lower, " as "); idx >= 0 {
		id = strings.TrimSpace(rest[:idx])
		alias = strings.TrimSpace(rest[idx+4:])
		return id, alias
	}
	return strings.TrimSpace(rest), ""
}

func parseSeqBlockOpen(trimmed string) (kind, label string, ok bool) {
	lower := strings.ToLower(trimmed)
	for _, kw := range []string{"loop", "alt", "opt", "par", "critical", "break"} {
		if lower == kw {
			return kw, "", true
		}
		if strings.HasPrefix(lower, kw+" ") {
			return kw, strings.TrimSpace(trimmed[len(kw)+1:]), true
		}
	}
	return "", "", false
}

func parseSeqBlockMid(trimmed string) (kind, label string, ok bool) {
	lower := strings.ToLower(trimmed)
	for _, kw := range []string{"else", "and", "option"} {
		if lower == kw {
			return kw, "", true
		}
		if strings.HasPrefix(lower, kw+" ") {
			return kw, strings.TrimSpace(trimmed[len(kw)+1:]), true
		}
	}
	return "", "", false
}

func parseSeqNote(trimmed string, ensure func(string, string, bool) int) (seqEvent, bool) {
	colon := strings.IndexByte(trimmed, ':')
	if colon < 0 {
		return seqEvent{}, false
	}
	head := strings.TrimSpace(trimmed[5:colon])
	text := strings.TrimSpace(trimmed[colon+1:])
	lowerHead := strings.ToLower(head)

	ev := seqEvent{kind: seqNote, label: text}
	switch {
	case strings.HasPrefix(lowerHead, "over "):
		ev.notePlace = "over"
		targets := strings.Split(strings.TrimSpace(head[5:]), ",")
		ev.from = ensure(targets[0], "", false)
		ev.to = ev.from
		if len(targets) > 1 {
			if idx := ensure(targets[1], "", false); idx >= 0 {
				ev.to = idx
			}
		}
	case strings.HasPrefix(lowerHead, "left of "):
		ev.notePlace = "left"
		ev.from = ensure(strings.TrimSpace(head[8:]), "", false)
		ev.to = ev.from
	case strings.HasPrefix(lowerHead, "right of "):
		ev.notePlace = "right"
		ev.from = ensure(strings.TrimSpace(head[9:]), "", false)
		ev.to = ev.from
	default:
		return seqEvent{}, false
	}
	if ev.from < 0 {
		return seqEvent{}, false
	}
	return ev, true
}

func parseSeqMessage(trimmed string, ensure func(string, string, bool) int) (seqEvent, bool) {
	arrows := []struct {
		tok    string
		dashed bool
		failed bool
	}{
		{"<<-->>", true, false},
		{"<<->>", false, false},
		{"-->>", true, false},
		{"->>", false, false},
		{"--x", true, true},
		{"-x", false, true},
		{"--)", true, false},
		{"-)", false, false},
		{"-->", true, false},
		{"->", false, false},
	}

	arrowIdx := -1
	arrowLen := 0
	var dashed, failed bool
	for _, a := range arrows {
		if idx := strings.Index(trimmed, a.tok); idx > 0 {
			arrowIdx = idx
			arrowLen = len(a.tok)
			dashed = a.dashed
			failed = a.failed
			break
		}
	}
	if arrowIdx < 0 {
		return seqEvent{}, false
	}

	left := strings.TrimSpace(trimmed[:arrowIdx])
	rest := strings.TrimSpace(trimmed[arrowIdx+arrowLen:])
	colon := strings.IndexByte(rest, ':')
	var right, label string
	if colon >= 0 {
		right = strings.TrimSpace(rest[:colon])
		label = strings.TrimSpace(rest[colon+1:])
	} else {
		right = rest
	}
	from := ensure(left, "", false)
	to := ensure(right, "", false)
	if from < 0 || to < 0 {
		return seqEvent{}, false
	}
	return seqEvent{
		kind:   seqMsg,
		from:   from,
		to:     to,
		label:  label,
		dashed: dashed,
		failed: failed,
	}, true
}

func renderMermaidSequence(lines []string, width int, t Theme) ([]string, bool) {
	d, ok := parseMermaidSequence(lines)
	if !ok {
		return nil, false
	}
	if width < 28 {
		width = 28
	}

	n := len(d.participants)
	usableW := max(width-2, 24)

	// 1. 计算每个参与者方框宽度与最小泳道间距
	boxW := make([]int, n)
	maxBox := max(usableW/max(n, 1)-2, 6)
	for i, p := range d.participants {
		name := p.alias
		if p.actor {
			name = "☺ " + name
		}
		w := VisibleWidth(name) + 4
		if w < 6 {
			w = 6
		}
		if w > maxBox && n > 1 {
			w = maxBox
		}
		boxW[i] = w
	}

	// 计算相邻泳道期望间隔（根据直接相邻消息与参与者宽度）
	gap := make([]int, max(n-1, 0))
	for i := 0; i < n-1; i++ {
		gap[i] = (boxW[i]+boxW[i+1])/2 + 4
	}
	for _, ev := range d.events {
		if ev.kind != seqMsg || ev.from == ev.to {
			continue
		}
		lo, hi := min(ev.from, ev.to), max(ev.from, ev.to)
		if hi-lo == 1 {
			want := min(VisibleWidth(ev.label)+4, 34)
			if want > gap[lo] {
				gap[lo] = want
			}
		}
	}

	// 若总宽度超容器，均匀压缩相邻泳道间隔，再必要时收缩盒子宽度
	calcTotalW := func() int {
		if n == 1 {
			return boxW[0] + 20
		}
		total := boxW[0]/2 + boxW[n-1]/2 + 2
		for _, g := range gap {
			total += g
		}
		return total
	}

	extraRight := 2
	for _, ev := range d.events {
		if ev.kind == seqMsg && ev.from == ev.to {
			need := min(VisibleWidth(ev.label)+8, 28)
			if need > extraRight {
				extraRight = need
			}
		}
	}

	for calcTotalW()+extraRight > usableW {
		shrunk := false
		for i := range gap {
			minG := (boxW[i]+boxW[i+1])/2 + 2
			if gap[i] > minG {
				gap[i]--
				shrunk = true
			}
		}
		if !shrunk {
			if extraRight > 8 {
				extraRight--
				continue
			}
			for i := range boxW {
				if boxW[i] > 6 {
					boxW[i]--
					shrunk = true
				}
			}
			if !shrunk {
				break
			}
		}
	}

	// 计算各泳道中心 X 坐标（留左侧 margin=2 给控制块边框）
	marginL := 2
	centerX := make([]int, n)
	centerX[0] = marginL + boxW[0]/2
	for i := 1; i < n; i++ {
		centerX[i] = centerX[i-1] + gap[i-1]
	}
	canvasW := max(centerX[n-1]+boxW[n-1]/2+extraRight+marginL, usableW)
	if canvasW > usableW {
		canvasW = usableW
	}

	// 2. 预布局每个事件行高度与包装文案
	type placedEvent struct {
		ev         seqEvent
		y          int
		h          int
		labelLines []string
	}

	yCursor := 0
	if d.title != "" {
		yCursor += 2
	}
	topBoxY := yCursor
	yCursor += 4 // 3 行顶部参与者盒 + 1 行间距

	var placed []placedEvent
	for _, ev := range d.events {
		switch ev.kind {
		case seqBlockStart, seqBlockMid, seqBlockEnd:
			placed = append(placed, placedEvent{ev: ev, y: yCursor, h: 1})
			yCursor += 1
			if ev.kind == seqBlockEnd {
				yCursor += 1
			}
		case seqNote:
			noteW := min(max(VisibleWidth(ev.label)+4, 12), max(canvasW-6, 12))
			wrapped := wrapPlainText(ev.label, max(noteW-4, 8))
			if len(wrapped) == 0 {
				wrapped = []string{""}
			}
			h := len(wrapped) + 2
			placed = append(placed, placedEvent{ev: ev, y: yCursor, h: h, labelLines: wrapped})
			yCursor += h + 1
		case seqMsg:
			if ev.from == ev.to {
				avail := max(canvasW-centerX[ev.from]-7, 8)
				wrapped := wrapPlainText(ev.label, avail)
				h := max(len(wrapped)+1, 3)
				placed = append(placed, placedEvent{ev: ev, y: yCursor, h: h, labelLines: wrapped})
				yCursor += h + 1
				continue
			}
			lo, hi := min(ev.from, ev.to), max(ev.from, ev.to)
			span := max(centerX[hi]-centerX[lo]-4, 8)
			wrapped := wrapPlainText(ev.label, span)
			h := len(wrapped) + 1
			placed = append(placed, placedEvent{ev: ev, y: yCursor, h: h, labelLines: wrapped})
			yCursor += h + 1
		}
	}
	botBoxY := yCursor
	canvasH := botBoxY + 3

	canvas := newDiagramCanvas(canvasW, canvasH)

	// 标题
	if d.title != "" {
		canvas.drawCenteredText(0, canvasW-1, 0, d.title, roleAccent, true)
	}

	// 3. 生命线（先画竖线，再画上下盒子以自动形成 ┬ 和 ┴）
	for i := 0; i < n; i++ {
		if centerX[i] < canvasW {
			canvas.drawVLine(centerX[i], topBoxY+2, botBoxY, roleBorder)
		}
	}

	// 4. 顶部与底部参与者盒
	for i, p := range d.participants {
		left := centerX[i] - boxW[i]/2
		if left < 0 {
			left = 0
		}
		if left+boxW[i] > canvasW {
			boxW[i] = max(canvasW-left, 4)
		}
		name := p.alias
		if p.actor {
			name = "☺ " + name
		}
		canvas.drawBox(left, topBoxY, boxW[i], 3, []string{name}, false, roleAccent, roleAccent, true)
		canvas.drawBox(left, botBoxY, boxW[i], 3, []string{name}, false, roleAccent, roleAccent, true)
	}

	// 5. 控制块栈 (alt / loop / opt / par)
	blockMinX := max(centerX[0]-boxW[0]/2-1, 0)
	blockMaxX := min(centerX[n-1]+boxW[n-1]/2+1, canvasW-1)
	for _, pe := range placed {
		if pe.ev.kind == seqMsg && pe.ev.from == pe.ev.to {
			rx := min(centerX[pe.ev.from]+6+VisibleWidth(pe.ev.label), canvasW-1)
			if rx > blockMaxX {
				blockMaxX = rx
			}
		}
	}

	type activeBlock struct {
		startY int
		kind   string
		label  string
		depth  int
	}
	var blockStack []activeBlock
	for _, pe := range placed {
		ev := pe.ev
		switch ev.kind {
		case seqBlockStart:
			blockStack = append(blockStack, activeBlock{
				startY: pe.y,
				kind:   ev.blockKind,
				label:  ev.label,
				depth:  len(blockStack),
			})
		case seqBlockMid:
			if len(blockStack) > 0 {
				top := blockStack[len(blockStack)-1]
				bx1 := min(blockMinX+top.depth, max(canvasW-8, 0))
				bx2 := max(blockMaxX-top.depth, bx1+12)
				bx2 = min(bx2, canvasW-1)
				canvas.drawDashedHLine(bx1+1, bx2-1, pe.y, roleKeyword)
				badge := fmt.Sprintf("[%s]", ev.blockKind)
				if ev.label != "" {
					badge += " " + ev.label
				}
				canvas.drawText(bx1+2, pe.y, ClipToWidth(badge, max(bx2-bx1-3, 1), "…"), roleKeyword, false)
			}
		case seqBlockEnd:
			if len(blockStack) > 0 {
				top := blockStack[len(blockStack)-1]
				blockStack = blockStack[:len(blockStack)-1]
				bx1 := min(blockMinX+top.depth, max(canvasW-8, 0))
				bx2 := max(blockMaxX-top.depth, bx1+12)
				bx2 = min(bx2, canvasW-1)
				canvas.drawHLine(bx1, bx2, top.startY, roleKeyword)
				canvas.drawHLine(bx1, bx2, pe.y, roleKeyword)
				canvas.drawVLine(bx1, top.startY, pe.y, roleKeyword)
				canvas.drawVLine(bx2, top.startY, pe.y, roleKeyword)
				badge := fmt.Sprintf("[%s]", top.kind)
				if top.label != "" {
					badge += " " + top.label
				}
				canvas.drawText(bx1+2, top.startY, ClipToWidth(badge, max(bx2-bx1-3, 1), "…"), roleKeyword, true)
			}
		case seqNote:
			needW := 4
			for _, nl := range pe.labelLines {
				needW = max(needW, VisibleWidth(nl)+4)
			}
			var nx1, nx2 int
			switch ev.notePlace {
			case "left":
				nx2 = max(centerX[ev.from]-1, needW-1)
				nx1 = max(nx2-needW+1, 0)
			case "right":
				nx1 = min(centerX[ev.from]+1, max(canvasW-needW, 0))
				nx2 = min(nx1+needW-1, canvasW-1)
			default:
				mid := (centerX[ev.from] + centerX[ev.to]) / 2
				w := min(needW, max(canvasW-2, 4))
				nx1 = clampInt(mid-w/2, 0, max(canvasW-w, 0))
				nx2 = min(nx1+w-1, canvasW-1)
			}
			// 清空 Note 覆盖区域的生命线竖线，让便签浮在生命线上层
			for ny := pe.y; ny < pe.y+pe.h; ny++ {
				for nx := nx1; nx <= nx2; nx++ {
					if canvas.inBounds(nx, ny) {
						canvas.clearWideAt(nx, ny)
						canvas.cells[ny][nx] = diagramCell{}
					}
				}
			}
			canvas.drawBox(nx1, pe.y, nx2-nx1+1, pe.h, pe.labelLines, true, roleWarning, roleWarning, false)
		case seqMsg:
			if ev.from == ev.to {
				x := centerX[ev.from]
				rx := min(x+4, canvasW-1)
				botY := pe.y + max(pe.h-1, 2)
				if rx > x+1 {
					canvas.addMask(x, pe.y, maskRight, roleOperator)
					canvas.drawHLine(x+1, rx, pe.y, roleOperator)
					canvas.addMask(rx, pe.y, maskLeft|maskDown, roleOperator)
					canvas.drawVLine(rx, pe.y+1, botY, roleOperator)
					canvas.setRune(x+1, botY, '◀', roleOperator, false)
					if x+2 <= rx {
						canvas.drawHLine(x+2, rx, botY, roleOperator)
						canvas.addMask(rx, botY, maskLeft|maskUp, roleOperator)
					}
					for li, line := range pe.labelLines {
						canvas.drawText(rx+2, pe.y+li, line, roleText, false)
					}
				}
				continue
			}

			xFrom, xTo := centerX[ev.from], centerX[ev.to]
			lo, hi := min(xFrom, xTo), max(xFrom, xTo)
			arrowY := pe.y + len(pe.labelLines)
			for li, line := range pe.labelLines {
				canvas.drawCenteredText(lo+1, hi-1, pe.y+li, line, roleText, false)
			}

			lineRole := roleOperator
			if ev.dashed {
				lineRole = roleMuted
			}
			if ev.failed {
				lineRole = roleError
			}

			if xFrom < xTo {
				if xFrom+1 <= xTo-2 {
					if ev.dashed {
						canvas.drawDashedHLine(xFrom+1, xTo-2, arrowY, lineRole)
					} else {
						canvas.addMask(xFrom, arrowY, maskRight, lineRole)
						canvas.drawHLine(xFrom+1, xTo-2, arrowY, lineRole)
					}
				}
				head := '▶'
				if ev.failed {
					head = '✕'
				}
				canvas.setRune(xTo-1, arrowY, head, lineRole, false)
			} else {
				if xTo+2 <= xFrom-1 {
					if ev.dashed {
						canvas.drawDashedHLine(xTo+2, xFrom-1, arrowY, lineRole)
					} else {
						canvas.drawHLine(xTo+2, xFrom-1, arrowY, lineRole)
						canvas.addMask(xFrom, arrowY, maskLeft, lineRole)
					}
				}
				head := '◀'
				if ev.failed {
					head = '✕'
				}
				canvas.setRune(xTo+1, arrowY, head, lineRole, false)
			}
		}
	}

	rendered := canvas.renderLines(width, t)
	out := make([]string, len(rendered))
	for i, l := range rendered {
		out[i] = ClipToWidth(" "+l, width, "…")
	}
	return out, true
}

func wrapPlainText(s string, maxW int) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if maxW <= 1 || VisibleWidth(s) <= maxW {
		return []string{s}
	}
	rawLines := wrapStyledLine(s, maxW)
	out := make([]string, 0, len(rawLines))
	for _, rl := range rawLines {
		tr := strings.TrimSpace(rl)
		if tr != "" {
			out = append(out, tr)
		}
	}
	if len(out) == 0 {
		return []string{ClipToWidth(s, maxW, "…")}
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
