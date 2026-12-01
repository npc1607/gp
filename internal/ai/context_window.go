package ai

import (
	"encoding/json"
	"strings"
	"sync"
)

// DefaultContextWindow 未命中插件目录或主流公开模型族时的默认上下文窗口 (128k)
const DefaultContextWindow int64 = 128000

// ModelInfo 描述 Provider 模型目录返回的启用状态与上下文窗口等元信息
type ModelInfo struct {
	ID            string
	DisplayName   string
	ContextWindow int64
	IsEnabled     *bool
}

// ContextWindowCapable 可选扩展接口：Provider 可实现此接口返回模型真实的上下文窗口上限
type ContextWindowCapable interface {
	ContextWindow(modelName string) int64
}

// ContextWindowMatcher 根据 providerID 与 modelName 动态解析上下文窗口大小
type ContextWindowMatcher func(providerID, modelName string) (int64, bool)

var (
	cwMu              sync.RWMutex
	cwMatchers        []ContextWindowMatcher
	dynamicCWByModel  = make(map[string]int64) // normalized "provider/model" or "model" -> tokens
)

// RegisterContextWindowMatcher 注册自定义上下文窗口解析器（后注册的优先生效）
func RegisterContextWindowMatcher(m ContextWindowMatcher) {
	if m == nil {
		return
	}
	cwMu.Lock()
	defer cwMu.Unlock()
	cwMatchers = append(cwMatchers, m)
}

// SetDynamicContextWindow 记录运行时从线上目录或 auth_models 缓存加载的模型上下文窗口上限
func SetDynamicContextWindow(providerID, modelID string, contextWindow int64) {
	if contextWindow <= 0 {
		return
	}
	p := NormalizePluginID(providerID)
	m := strings.ToLower(strings.TrimSpace(modelID))
	if m == "" {
		return
	}
	cwMu.Lock()
	defer cwMu.Unlock()
	if p != "" {
		dynamicCWByModel[p+"/"+m] = contextWindow
	}
	if _, exists := dynamicCWByModel[m]; !exists || p == "" {
		dynamicCWByModel[m] = contextWindow
	}
}

func lookupDynamicContextWindow(providerID, modelName string) int64 {
	p := NormalizePluginID(providerID)
	m := strings.ToLower(strings.TrimSpace(modelName))
	if m == "" {
		return 0
	}
	cwMu.RLock()
	defer cwMu.RUnlock()
	if strings.Contains(m, "/") {
		if v := dynamicCWByModel[m]; v > 0 {
			return v
		}
		if prefix, after, ok := strings.Cut(m, "/"); ok {
			np := NormalizePluginID(prefix)
			if v := dynamicCWByModel[np+"/"+after]; v > 0 {
				return v
			}
			m = after
			if p == "" {
				p = np
			}
		}
	}
	if p != "" {
		if v := dynamicCWByModel[p+"/"+m]; v > 0 {
			return v
		}
	}
	return dynamicCWByModel[m]
}

// ResolveContextWindow 解析指定 Provider 与模型真实的上下文窗口上限（单位：token）。
// 优先级：1) 线上/auth_models 动态目录缓存；2) Provider.ContextWindow；3) 插件目录匹配器；4) 通用公开模型族规则；5) DefaultContextWindow。
func ResolveContextWindow(prov Provider, providerID, modelName string) int64 {
	if dyn := lookupDynamicContextWindow(providerID, modelName); dyn > 0 {
		return dyn
	}
	if prov != nil {
		if cwc, ok := prov.(ContextWindowCapable); ok {
			if cw := cwc.ContextWindow(modelName); cw > 0 {
				return cw
			}
		}
		if providerID == "" {
			providerID = prov.Name()
		}
	}

	cwMu.RLock()
	for i := len(cwMatchers) - 1; i >= 0; i-- {
		if cw, ok := cwMatchers[i](providerID, modelName); ok && cw > 0 {
			cwMu.RUnlock()
			return cw
		}
	}
	cwMu.RUnlock()

	return defaultContextWindowForPublicModel(modelName)
}

func defaultContextWindowForPublicModel(modelName string) int64 {
	m := strings.ToLower(strings.TrimSpace(modelName))
	if m == "" || m == "auto" {
		return DefaultContextWindow
	}
	if _, after, ok := strings.Cut(m, "/"); ok {
		m = after
	}

	switch {
	case strings.Contains(m, "gemini"),
		strings.Contains(m, "gpt-4.1"),
		strings.Contains(m, "q35"),
		strings.Contains(m, "q3-coder"),
		strings.Contains(m, "qwen3-coder"):
		return 1000000
	case strings.Contains(m, "kimi"),
		strings.Contains(m, "moonshot"):
		return 256000
	case strings.Contains(m, "claude"),
		strings.Contains(m, "minimax"),
		strings.Contains(m, "glm-4.7"),
		strings.Contains(m, "glm-5"),
		strings.Contains(m, "gpt-5"),
		strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"):
		return 200000
	case strings.Contains(m, "gpt-4o"),
		strings.Contains(m, "deepseek"),
		strings.Contains(m, "qwen"),
		strings.Contains(m, "glm"):
		return 128000
	default:
		return DefaultContextWindow
	}
}

// ParseModelsPayload 解析兼容 OpenAI /models 及常见扩展格式的模型列表（提取可选 context_window / max_input_tokens）。
func ParseModelsPayload(raw []byte) ([]ModelInfo, error) {
	var body struct {
		Data []struct {
			ID               string `json:"id"`
			Name             string `json:"name,omitempty"`
			DisplayName      string `json:"display_name,omitempty"`
			IsEnabled        *bool  `json:"is_enabled,omitempty"`
			ContextWindow    int64  `json:"context_window,omitempty"`
			ContextLength    int64  `json:"context_length,omitempty"`
			MaxInputTokens   int64  `json:"max_input_tokens,omitempty"`
			MaxContextTokens int64  `json:"max_context_tokens,omitempty"`
			InputTokenLimit  int64  `json:"input_token_limit,omitempty"`
			Limits           *struct {
				ContextWindow  int64 `json:"context_window,omitempty"`
				MaxInputTokens int64 `json:"max_input_tokens,omitempty"`
			} `json:"limits,omitempty"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(body.Data))
	for _, item := range body.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		if item.IsEnabled != nil && !*item.IsEnabled {
			continue
		}
		cw := firstPositive(
			item.MaxInputTokens,
			item.ContextWindow,
			item.ContextLength,
			item.MaxContextTokens,
			item.InputTokenLimit,
		)
		if cw <= 0 && item.Limits != nil {
			cw = firstPositive(item.Limits.MaxInputTokens, item.Limits.ContextWindow)
		}
		disp := strings.TrimSpace(item.DisplayName)
		if disp == "" {
			disp = strings.TrimSpace(item.Name)
		}
		if disp == "" {
			disp = id
		}
		out = append(out, ModelInfo{
			ID:            id,
			DisplayName:   disp,
			ContextWindow: cw,
			IsEnabled:     item.IsEnabled,
		})
	}
	return out, nil
}

func firstPositive(vals ...int64) int64 {
	for _, v := range vals {
		if v > 0 {
			return v
		}
	}
	return 0
}
