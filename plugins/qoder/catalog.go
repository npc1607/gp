package qoder

import (
	"strings"

	"gp/internal/ai"
)

// ModelMeta 描述 Qoder 官方模型目录的元数据与思考深度配置（对齐 qoder-bridge catalog）
type ModelMeta struct {
	Key            string
	DisplayName    string
	MaxInputTokens int
	IsVL           bool
	IsReasoning    bool
	HasThinkingCfg bool
	HasDisabled    bool
	Efforts        []string // 按强度升序排列的合法 effort 集合
	DefaultEffort  string
}

var qoderCatalog = map[string]ModelMeta{
	"auto": {
		Key: "auto", DisplayName: "Auto", MaxInputTokens: 200000, IsVL: true, IsReasoning: false,
	},
	"ultimate": {
		Key: "ultimate", DisplayName: "Ultimate", MaxInputTokens: 1000000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "high",
	},
	"performance": {
		Key: "performance", DisplayName: "Performance", MaxInputTokens: 1000000, IsVL: true, IsReasoning: false,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "medium",
	},
	"efficient": {
		Key: "efficient", DisplayName: "Efficient", MaxInputTokens: 200000, IsVL: true, IsReasoning: false,
	},
	"smodel": {
		Key: "smodel", DisplayName: "Sonus", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "high",
	},
	"cmodel": {
		Key: "cmodel", DisplayName: "Cantus", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"low", "medium", "high", "xhigh", "max"}, DefaultEffort: "high",
	},
	"qmodel_38max": {
		Key: "qmodel_38max", DisplayName: "Qwen3.8-Max", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"low", "medium", "xhigh"}, DefaultEffort: "xhigh",
	},
	"qfmodel": {
		Key: "qfmodel", DisplayName: "Qwen3.8-Flash", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"low", "medium", "xhigh"}, DefaultEffort: "medium",
	},
	"qmodel_latest": {
		Key: "qmodel_latest", DisplayName: "Qwen3.7-Max", MaxInputTokens: 1000000, IsVL: true, IsReasoning: false,
		HasThinkingCfg: true, HasDisabled: true,
	},
	"qmodel": {
		Key: "qmodel", DisplayName: "Qwen3.7-Plus", MaxInputTokens: 1000000, IsVL: true, IsReasoning: false,
		HasThinkingCfg: true, HasDisabled: true,
	},
	"q37fmodel": {
		Key: "q37fmodel", DisplayName: "Qwen3.7-Flash", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
	},
	"kmodel_latest": {
		Key: "kmodel_latest", DisplayName: "Kimi-K3", MaxInputTokens: 180000, IsVL: true, IsReasoning: false,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"low", "high", "max"}, DefaultEffort: "max",
	},
	"kmodel": {
		Key: "kmodel", DisplayName: "Kimi-K2.8-Preview", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"low", "high", "max"}, DefaultEffort: "max",
	},
	"gmodel": {
		Key: "gmodel", DisplayName: "GLM-5.3", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"low", "high", "max"}, DefaultEffort: "max",
	},
	"gfmodel": {
		Key: "gfmodel", DisplayName: "GLM-5.3-Flash", MaxInputTokens: 1000000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: false,
		Efforts: []string{"high", "max"}, DefaultEffort: "max",
	},
	"gm51model": {
		Key: "gm51model", DisplayName: "GLM-5.2", MaxInputTokens: 180000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"high", "max"}, DefaultEffort: "max",
	},
	"dmodel": {
		Key: "dmodel", DisplayName: "DeepSeek-V4-Pro", MaxInputTokens: 1000000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"high", "max"}, DefaultEffort: "max",
	},
	"dfmodel": {
		Key: "dfmodel", DisplayName: "DeepSeek-Flash", MaxInputTokens: 1000000, IsVL: true, IsReasoning: true,
		HasThinkingCfg: true, HasDisabled: true,
		Efforts: []string{"low", "high", "max"}, DefaultEffort: "max",
	},
	"mmodel": {
		Key: "mmodel", DisplayName: "MiniMax-M3", MaxInputTokens: 180000, IsVL: true, IsReasoning: false,
	},
}

var qoderAliases = map[string]string{
	"qoder-auto":        "auto",
	"qwen3.8-max":       "qmodel_38max",
	"qwen3.8-flash":     "qfmodel",
	"qwen3.7-max":       "qmodel_latest",
	"qwen3.7-plus":      "qmodel",
	"qwen3.7-flash":     "q37fmodel",
	"deepseek-v4-pro":   "dmodel",
	"deepseek-v4-flash": "dfmodel",
	"glm-5.3":           "gmodel",
	"glm-5.3-flash":     "gfmodel",
	"glm-5.2":           "gm51model",
	"kimi-k3":           "kmodel_latest",
	"kimi-k2.8-preview": "kmodel",
	"minimax-m3":        "mmodel",
	"minimax-m2.7":      "mmodel",
}

var effortRankMap = map[string]int{
	"none": 0, "off": 0, "disabled": 0,
	"minimal": 1, "low": 2, "medium": 3, "on": 3,
	"high": 4, "xhigh": 5, "max": 6,
}

var effortBudgetHint = map[string]int{
	"low":    2048,
	"medium": 8192,
	"high":   16384,
	"xhigh":  24576,
	"max":    32768,
}

// ResolveModelKey 将模型拼写或友好别名归一化为 Qoder 上游模型 Key
func ResolveModelKey(model string) string {
	m := strings.TrimSpace(model)
	lower := strings.ToLower(m)
	for _, pfx := range []string{"qoder/", "qcorder/"} {
		if strings.HasPrefix(lower, pfx) {
			m = strings.TrimSpace(m[len(pfx):])
			lower = strings.ToLower(m)
			break
		}
	}
	if m == "" {
		return "auto"
	}
	if canonical, ok := qoderAliases[lower]; ok {
		return canonical
	}
	if _, ok := qoderCatalog[lower]; ok {
		return lower
	}
	return m
}

// LookupModelMeta 查询 Qoder 模型元数据；未知模型返回合理的默认元信息
func LookupModelMeta(model string) (ModelMeta, bool) {
	key := ResolveModelKey(model)
	if meta, ok := qoderCatalog[strings.ToLower(key)]; ok {
		return meta, true
	}
	return ModelMeta{
		Key:            key,
		DisplayName:    key,
		MaxInputTokens: 200000,
	}, false
}

// ContextWindowForModel 从 Qoder 模型目录返回指定模型的上下文窗口上限
func ContextWindowForModel(model string) int64 {
	meta, _ := LookupModelMeta(model)
	if meta.MaxInputTokens > 0 {
		return int64(meta.MaxInputTokens)
	}
	return 200000
}

// ThinkingProfileForModel 返回指定 Qoder 模型真实支持的思考档位列表（供 UI 与归一化使用）
func ThinkingProfileForModel(model string) ai.ThinkingProfile {
	meta, known := LookupModelMeta(model)
	if !known || strings.EqualFold(meta.Key, "auto") {
		return ai.DefaultThinkingProfile()
	}

	if !meta.HasThinkingCfg {
		return ai.ThinkingProfile{
			Default: "off",
			Options: []ai.ThinkingOption{
				{ID: "off", Label: "off"},
				{ID: "on", Label: "on"},
			},
		}
	}

	var opts []ai.ThinkingOption
	if meta.HasDisabled {
		opts = append(opts, ai.ThinkingOption{ID: "off", Label: "off"})
	}
	if len(meta.Efforts) == 0 {
		opts = append(opts, ai.ThinkingOption{ID: "on", Label: "on"})
		def := "off"
		if !meta.HasDisabled {
			def = "on"
		}
		return ai.ThinkingProfile{Default: def, Options: opts}
	}

	for _, e := range meta.Efforts {
		opts = append(opts, ai.ThinkingOption{
			ID:           e,
			Label:        e,
			BudgetTokens: effortBudgetHint[e],
		})
	}
	def := "off"
	if !meta.HasDisabled {
		def = meta.DefaultEffort
		if def == "" {
			def = meta.Efforts[0]
		}
	}
	return ai.ThinkingProfile{Default: def, Options: opts}
}

// NormalizeReasoningEffort 将统一 ThinkingLevel 映射为 Qoder 上游 parameters.reasoning_effort 与 is_reasoning
// 对齐 qoder-bridge：关闭映射为 "none"；不支持的档位（如对仅支持 low/high/max 的模型传 medium）按最近邻归一化，避免被上游静默忽略。
func NormalizeReasoningEffort(model, level string) (wireEffort string, isReasoning bool) {
	meta, known := LookupModelMeta(model)
	e := strings.ToLower(strings.TrimSpace(level))
	if e == "" {
		return "", meta.IsReasoning
	}
	if e == "off" || e == "none" || e == "disabled" || e == "disable" || e == "false" || e == "0" || e == "no" {
		return "none", false
	}

	if !known || !meta.HasThinkingCfg {
		if e == "on" {
			if strings.EqualFold(meta.Key, "auto") {
				return "medium", true
			}
			return "", true
		}
		if strings.EqualFold(meta.Key, "auto") || !known {
			return e, true
		}
		return "", true
	}

	if len(meta.Efforts) == 0 {
		// 如 qmodel_latest / qmodel：仅有开关而无细分 effort 档位
		return "", true
	}

	for _, s := range meta.Efforts {
		if s == e {
			return s, true
		}
	}

	wantRank, ok := effortRankMap[e]
	def := meta.DefaultEffort
	if def == "" {
		def = meta.Efforts[len(meta.Efforts)/2]
	}
	if !ok {
		return def, true
	}

	defRank := effortRankMap[def]
	best := meta.Efforts[0]
	bestScore := 1 << 30
	for _, cand := range meta.Efforts {
		cr := effortRankMap[cand]
		diff := cr - wantRank
		if diff < 0 {
			diff = -diff
		}
		tie := cr - defRank
		if tie < 0 {
			tie = -tie
		}
		score := diff*10 + tie
		if score < bestScore {
			bestScore = score
			best = cand
		}
	}
	return best, true
}
