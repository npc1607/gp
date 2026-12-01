package agent

import (
	"sort"
	"strings"
	"sync"
)

// PromptContext 描述当前运行时环境，用于决定哪些能力说明需要注入系统前缀
type PromptContext struct {
	IsInteractive bool
}

// PromptContributor 定义可插拔的系统能力说明单元（统一按静态前缀注入，保护 KV/Prefix Cache）
type PromptContributor interface {
	ID() string
	Priority() int
	Enabled(ctx PromptContext) bool
	Render(ctx PromptContext) string
}

type funcPromptContributor struct {
	id       string
	priority int
	enabled  func(PromptContext) bool
	render   func(PromptContext) string
}

// NewFuncPromptContributor 构造轻量的函数式能力说明贡献者
func NewFuncPromptContributor(id string, priority int, enabled func(PromptContext) bool, render func(PromptContext) string) PromptContributor {
	return &funcPromptContributor{
		id:       id,
		priority: priority,
		enabled:  enabled,
		render:   render,
	}
}

func (c *funcPromptContributor) ID() string    { return c.id }
func (c *funcPromptContributor) Priority() int { return c.priority }
func (c *funcPromptContributor) Enabled(ctx PromptContext) bool {
	if c.enabled == nil {
		return true
	}
	return c.enabled(ctx)
}
func (c *funcPromptContributor) Render(ctx PromptContext) string {
	if c.render == nil {
		return ""
	}
	return c.render(ctx)
}

// PromptAssembler 负责管理 PromptContributor 的注册、确定性排序与逐段去重组装
type PromptAssembler struct {
	mu           sync.RWMutex
	contributors map[string]PromptContributor
}

func NewPromptAssembler() *PromptAssembler {
	return &PromptAssembler{
		contributors: make(map[string]PromptContributor),
	}
}

func (a *PromptAssembler) Register(cs ...PromptContributor) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.contributors == nil {
		a.contributors = make(map[string]PromptContributor)
	}
	for _, c := range cs {
		if c == nil || strings.TrimSpace(c.ID()) == "" {
			continue
		}
		a.contributors[c.ID()] = c
	}
}

func (a *PromptAssembler) sorted() []PromptContributor {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]PromptContributor, 0, len(a.contributors))
	for _, c := range a.contributors {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority() != out[j].Priority() {
			return out[i].Priority() < out[j].Priority()
		}
		return out[i].ID() < out[j].ID()
	})
	return out
}

// Assemble 按优先级汇总已启用的提示词片段，并对 existingSys 中的已有片段逐段去重
func (a *PromptAssembler) Assemble(ctx PromptContext, existingSys string) string {
	if a == nil {
		return ""
	}
	var parts []string
	for _, c := range a.sorted() {
		if !c.Enabled(ctx) {
			continue
		}
		if rendered := strings.TrimSpace(c.Render(ctx)); rendered != "" {
			if existingSys != "" && strings.Contains(existingSys, rendered) {
				continue
			}
			parts = append(parts, rendered)
		}
	}
	return strings.Join(parts, "\n\n")
}
