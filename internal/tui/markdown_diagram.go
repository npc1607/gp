package tui

import "strings"

func isDiagramFenceLang(lang string) bool {
	return strings.EqualFold(strings.TrimSpace(lang), "mermaid")
}

func detectMermaidKind(lines []string) string {
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		lower := strings.ToLower(trimmed)
		switch {
		case lower == "mindmap" || strings.HasPrefix(lower, "mindmap "):
			return "mindmap"
		case lower == "sequencediagram" || strings.HasPrefix(lower, "sequencediagram "):
			return "sequence"
		case lower == "flowchart" || strings.HasPrefix(lower, "flowchart ") || lower == "graph" || strings.HasPrefix(lower, "graph "):
			return "flowchart"
		case lower == "statediagram" || lower == "statediagram-v2" || strings.HasPrefix(lower, "statediagram ") || strings.HasPrefix(lower, "statediagram-v2 "):
			return "state"
		case lower == "pie" || strings.HasPrefix(lower, "pie "):
			return "pie"
		default:
			return ""
		}
	}
	return ""
}

func renderDiagramFenceBlock(lang string, lines []string, closed bool, width int, t Theme, cfg UIConfig) ([]string, bool) {
	if !isDiagramFenceLang(lang) {
		return nil, false
	}
	kind := detectMermaidKind(lines)
	if kind == "" {
		return nil, false
	}

	chip := CopyChip(cfg.Icons)
	makeHeader := func(displayKind string) string {
		label := t.Fg(t.Accent, "mermaid · "+displayKind) + " " + t.Fg(t.Muted, chip)
		return LabeledRule(width, t, t.BorderMuted, label, "left", 1)
	}

	if !closed {
		out := []string{makeHeader(kind)}
		shown := 0
		for _, raw := range lines {
			tr := strings.TrimSpace(raw)
			if tr == "" || strings.HasPrefix(tr, "%%") {
				continue
			}
			out = append(out, " "+t.Fg(t.Dim, ClipToWidth(tr, max(width-2, 8), "…")))
			shown++
			if shown >= 4 {
				break
			}
		}
		if shown == 0 {
			out = append(out, " "+t.ItalicFg(t.Dim, "rendering diagram…"))
		}
		out = append(out, LabeledRule(width, t, t.BorderMuted, t.ItalicFg(t.Dim, "streaming…"), "right", 1))
		return out, true
	}

	var body []string
	var ok bool
	displayKind := kind
	switch kind {
	case "mindmap":
		body, ok = renderMermaidMindmap(lines, width, t)
	case "sequence":
		body, ok = renderMermaidSequence(lines, width, t)
	case "flowchart":
		body, displayKind, ok = renderMermaidFlowchart(lines, width, false, t)
	case "state":
		body, displayKind, ok = renderMermaidFlowchart(lines, width, true, t)
	case "pie":
		body, ok = renderMermaidPie(lines, width, t)
	}
	if !ok || len(body) == 0 {
		return nil, false
	}

	out := make([]string, 0, len(body)+2)
	out = append(out, makeHeader(displayKind))
	for _, bl := range body {
		out = append(out, ClipToWidth(bl, width, "…"))
	}
	out = append(out, t.Fg(t.BorderMuted, strings.Repeat("─", width)))
	return out, true
}
