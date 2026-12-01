package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

type pieSlice struct {
	label string
	value float64
}

type pieDiagram struct {
	title    string
	showData bool
	slices   []pieSlice
}

func parseMermaidPie(lines []string) (*pieDiagram, bool) {
	d := &pieDiagram{}
	started := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") {
			continue
		}
		lower := strings.ToLower(trimmed)
		if !started {
			if lower == "pie" || strings.HasPrefix(lower, "pie ") {
				started = true
				if strings.Contains(lower, "showdata") {
					d.showData = true
				}
				if idx := strings.Index(lower, "title "); idx >= 0 {
					d.title = strings.TrimSpace(trimmed[idx+len("title "):])
				}
				continue
			}
			started = true
		}

		if strings.HasPrefix(lower, "title ") || strings.HasPrefix(lower, "title:") {
			d.title = strings.TrimSpace(strings.TrimPrefix(trimmed[5:], ":"))
			continue
		}
		if lower == "showdata" {
			d.showData = true
			continue
		}

		colon := strings.LastIndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		lbl := strings.TrimSpace(trimmed[:colon])
		lbl = strings.Trim(lbl, `"'`)
		valStr := strings.TrimSpace(trimmed[colon+1:])
		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil || val < 0 || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		if lbl == "" {
			lbl = "item"
		}
		d.slices = append(d.slices, pieSlice{label: lbl, value: val})
	}
	if len(d.slices) == 0 {
		return nil, false
	}
	return d, true
}

func renderMermaidPie(lines []string, width int, t Theme) ([]string, bool) {
	d, ok := parseMermaidPie(lines)
	if !ok {
		return nil, false
	}
	if width < 24 {
		width = 24
	}

	total := 0.0
	for _, s := range d.slices {
		total += s.value
	}
	if total <= 0 {
		total = 1
	}

	var out []string
	if d.title != "" {
		out = append(out, "  "+t.BoldFg(t.Accent, ClipToWidth(d.title, max(width-4, 8), "…")))
	}

	maxLabelW := min(max(width/3, 10), 22)
	labelW := 0
	for _, s := range d.slices {
		w := VisibleWidth(s.label)
		if w > labelW {
			labelW = w
		}
	}
	if labelW > maxLabelW {
		labelW = maxLabelW
	}

	statStrings := make([]string, len(d.slices))
	maxStatW := 0
	for i, s := range d.slices {
		pct := (s.value / total) * 100
		if d.showData {
			statStrings[i] = fmt.Sprintf("%5.1f%% (%s)", pct, formatPieValue(s.value))
		} else {
			statStrings[i] = fmt.Sprintf("%5.1f%%", pct)
		}
		if w := VisibleWidth(statStrings[i]); w > maxStatW {
			maxStatW = w
		}
	}

	barW := max(width-labelW-maxStatW-9, 8)
	if barW > 32 {
		barW = 32
	}

	palette := []diagramRole{roleAccent, roleOperator, roleKeyword, roleSuccess, roleWarning, roleError}
	for i, s := range d.slices {
		col := roleColor(palette[i%len(palette)], t)
		lbl := ClipToWidth(s.label, labelW, "…")
		lblPad := strings.Repeat(" ", max(labelW-VisibleWidth(lbl), 0))

		filled := int(math.Round((s.value / total) * float64(barW)))
		if s.value > 0 && filled == 0 {
			filled = 1
		}
		if filled > barW {
			filled = barW
		}
		empty := barW - filled

		bar := t.Fg(col, strings.Repeat("█", filled)) + t.Fg(t.BorderMuted, strings.Repeat("░", empty))
		row := fmt.Sprintf("  %s %s%s  %s  %s",
			t.Fg(col, "●"),
			t.Fg(t.Text, lbl),
			lblPad,
			bar,
			t.Fg(t.Muted, statStrings[i]),
		)
		out = append(out, ClipToWidth(row, width, "…"))
	}
	return out, true
}

func formatPieValue(v float64) string {
	if math.Abs(v-math.Round(v)) < 1e-9 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.2f", v)
}
