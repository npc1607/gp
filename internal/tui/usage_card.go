package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"gp/internal/ai"
)

// UsageReportItem 保存 /usage 命令生成的账户配额与会话用量卡片数据，支持窗口缩放自适应重绘
type UsageReportItem struct {
	Provider      string
	Model         string
	Snapshot      *ai.QuotaSnapshot
	Supported     bool
	ErrMsg        string
	InputTokens   int64
	OutputTokens  int64
	ContextUsed   int64
	ContextWindow int64
}

func renderUsageCard(item *UsageReportItem, width int, t Theme, cfg UIConfig) []string {
	if item == nil {
		return nil
	}
	cardW := max(min(width-2, 92), 44)
	innerW := max(cardW-4, 24)

	prov := strings.TrimSpace(item.Provider)
	if prov == "" {
		prov = "unknown"
	}
	mod := strings.TrimSpace(item.Model)
	if mod == "" {
		mod = "-"
	}

	pIcon := ProviderIcon(prov, mod, cfg.Icons)
	title := t.BoldFg(t.Accent, "Usage") + " " + t.Fg(t.Dim, "·") + " "
	if pIcon != "" {
		title += t.Fg(t.Accent, pIcon) + " "
	}
	title += t.BoldFg(t.Text, prov) + t.Fg(t.Dim, "/") + t.Fg(t.SyntaxFunction, mod)
	if item.Snapshot != nil && !item.Snapshot.FetchedAt.IsZero() {
		title += " " + t.ItalicFg(t.Dim, item.Snapshot.FetchedAt.Format("15:04:05"))
	}

	var body []string
	padLine := func(s string) string {
		return " " + ClipToWidth(s, innerW, "…")
	}

	snap := item.Snapshot
	if snap != nil {
		// 1. 状态栏主映射摘要
		totalStr := "∞"
		if !snap.Unlimited {
			totalStr = formatQuotaNum(snap.Total)
		}
		summary := fmt.Sprintf("%s/%s", formatQuotaNum(snap.Used), totalStr)
		if snap.Unit != "" {
			summary += " " + snap.Unit
		}
		if snap.Label != "" {
			summary = snap.Label + " " + summary
		}

		activeColor := quotaThresholdColor(snap.Used, snap.Total, snap.Remaining, snap.Unlimited, t.Success, t)
		modeBadge := t.Fg(t.Muted, "(个人可用额度)")
		if snap.Label == "org" {
			modeBadge = t.Fg(t.Warning, "(个人额度为 0 → 回退组织共享池)")
		}
		activeRow := t.Fg(t.Muted, "Active  ") + " " + t.BoldFg(activeColor, summary) + "  " + modeBadge
		body = append(body, padLine(activeRow))

		// 2. 配额分桶进度条明细
		if len(snap.Buckets) > 0 {
			body = append(body, " ")
			body = append(body, padLine(t.Fg(t.Dim, "Buckets ──"+strings.Repeat("─", max(min(innerW-10, 48), 8)))))

			maxNameW := 8
			for _, b := range snap.Buckets {
				if w := VisibleWidth(b.Name); w > maxNameW {
					maxNameW = w
				}
			}
			if maxNameW > 18 {
				maxNameW = 18
			}

			barW := 14
			if innerW < 64 {
				barW = 10
			}

			unitSuffix := ""
			if snap.Unit != "" {
				unitSuffix = " " + snap.Unit
			}

			for _, b := range snap.Buckets {
				tag := t.Fg(t.SyntaxOperator, "[个人]")
				barFillColor := t.Success
				if b.Kind == "shared" {
					tag = t.Fg(t.SyntaxKeyword, "[组织池]")
					barFillColor = t.SyntaxKeyword
				}
				if !b.Available {
					barFillColor = t.Dim
				} else if b.Kind != "shared" {
					barFillColor = quotaThresholdColor(b.Used, b.Total, b.Remaining, b.Unlimited, t.Success, t)
				}

				bName := ClipToWidth(b.Name, maxNameW, "…")
				namePad := strings.Repeat(" ", max(maxNameW-VisibleWidth(bName), 0))
				tagPad := ""
				if b.Kind != "shared" {
					tagPad = " " // 对齐 [个人](6) 与 [组织池](8)
				}

				var pct float64
				var pctLabel string
				if b.Unlimited {
					pct = 0
					pctLabel = "   ∞  "
				} else if b.Total > 0 {
					pct = (b.Used / b.Total) * 100
					if pct < 0 {
						pct = 0
					}
					if pct > 100 {
						pct = 100
					}
					pctLabel = fmt.Sprintf("%5.1f%%", pct)
				} else {
					pctLabel = "  0.0%"
				}

				filled := int((pct / 100.0) * float64(barW))
				if b.Used > 0 && filled == 0 && !b.Unlimited {
					filled = 1
				}
				if filled > barW {
					filled = barW
				}
				bar := t.Fg(barFillColor, strings.Repeat("█", filled)) + t.Fg(t.BorderMuted, strings.Repeat("░", barW-filled))

				var statStr string
				if b.Unlimited {
					statStr = fmt.Sprintf("已用 %s%s (不限额)", formatQuotaNum(b.Used), unitSuffix)
				} else {
					statStr = fmt.Sprintf("%s/%s%s (余 %s)", formatQuotaNum(b.Used), formatQuotaNum(b.Total), unitSuffix, formatQuotaNum(b.Remaining))
				}
				var extras []string
				if !b.Available {
					extras = append(extras, "不可用")
				}
				if b.ExpiresAt != "" {
					extras = append(extras, "到期 "+b.ExpiresAt)
				}
				if len(extras) > 0 {
					statStr += " · " + strings.Join(extras, " · ")
				}

				leftPart := fmt.Sprintf("%s%s %s%s  %s %s",
					tag, tagPad, t.Fg(t.Text, bName), namePad, bar, t.Fg(barFillColor, pctLabel))
				fullLine := leftPart + "  " + t.Fg(t.Muted, statStr)

				if VisibleWidth(fullLine) <= innerW {
					body = append(body, padLine(fullLine))
				} else {
					body = append(body, padLine(leftPart))
					body = append(body, padLine("         "+t.Fg(t.Muted, statStr)))
				}
			}
		}

		if item.ErrMsg != "" {
			body = append(body, padLine(t.Fg(t.Warning, "Warn    ")+" "+t.Fg(t.Warning, item.ErrMsg+"（展示最近缓存）")))
		}
	} else if !item.Supported {
		body = append(body, padLine(t.Fg(t.Muted, "Quota   ")+" "+t.Fg(t.Muted, fmt.Sprintf("当前厂商 (%s) 未提供账户配额/Credits 接口，仅统计会话 Token", prov))))
	} else if item.ErrMsg != "" {
		body = append(body, padLine(t.Fg(t.Error, "Error   ")+" "+t.Fg(t.Error, item.ErrMsg)))
	} else {
		body = append(body, padLine(t.Fg(t.Muted, "Quota   ")+" "+t.Fg(t.Muted, "暂无可用配额数据")))
	}

	// 3. 会话 Token 与数据来源
	body = append(body, " ")
	ctxPct := 0.0
	if item.ContextWindow > 0 {
		ctxPct = float64(item.ContextUsed) / float64(item.ContextWindow) * 100
	}
	sessLine := fmt.Sprintf("%s %s %s  %s %s",
		t.Fg(t.Muted, "Session "),
		t.Fg(t.SyntaxOperator, "↑"+FormatTokenCompact(item.InputTokens)),
		t.Fg(t.SyntaxKeyword, "↓"+FormatTokenCompact(item.OutputTokens)),
		t.Fg(t.Dim, "·"),
		t.Fg(t.Text, fmt.Sprintf("ctx %s/%s (%.1f%%)", FormatTokenCompact(item.ContextUsed), FormatTokenCompact(item.ContextWindow), ctxPct)),
	)
	body = append(body, padLine(sessLine))

	if snap != nil && snap.Source != "" {
		srcDisp := strings.TrimPrefix(snap.Source, "https://")
		body = append(body, padLine(t.Fg(t.Muted, "Source  ")+" "+t.Fg(t.Dim, srcDisp)))
	}

	return DrawFrame(body, cardW, t, t.Accent, title, "left", 1)
}

func quotaThresholdColor(used, total, remain float64, unlimited bool, normal lipgloss.Color, t Theme) lipgloss.Color {
	if unlimited || total <= 0 {
		return normal
	}
	ratio := used / total
	if remain <= 0 {
		ratio = 1.0
	}
	switch {
	case ratio >= 0.95:
		return t.Error
	case ratio >= 0.80:
		return t.Warning
	default:
		return normal
	}
}
