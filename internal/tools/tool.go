package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// ToolContext 工具执行的隔离上下文 (对齐 Pi 的 ToolContext)
// 彻底杜绝全局状态污染：每个 Agent 拥有自己独立的 Cwd 与环境映射
type ToolContext struct {
	context.Context
	AgentID      string
	SessionID    string
	CallID       string
	IsSubagent   bool
	Cwd          string
	Env          map[string]string
	AllowedPaths []string
	EventChan    chan<- ToolEvent
}

// ToolEvent 工具执行进度事件 (用于 TUI / 网关动态进度展示)
type ToolEvent struct {
	ToolName string
	Action   string // 比如 "reading main.go (1~100)" 或 bash 尾部输出摘要
	IsError  bool
	Stalled  bool // 长时间无新输出时标记为疑似卡住
}

// ImageAttachment 描述工具返回的多模态图片附件
type ImageAttachment struct {
	MimeType   string `json:"mime_type"`
	Base64Data string `json:"base64_data"`
	FileName   string `json:"file_name,omitempty"`
}

// ToolResult 工具执行输出
type ToolResult struct {
	Content string            `json:"content"`
	Images  []ImageAttachment `json:"images,omitempty"`
	IsError bool              `json:"is_error"`
	Details any               `json:"details,omitempty"`
}

// Tool 工具通用契约接口
type Tool interface {
	Name() string
	Description() string
	InputSchema() json.RawMessage
	Execute(ctx *ToolContext, rawArgs json.RawMessage) (*ToolResult, error)
}

// ReplayMode 工具幂等重放策略
type ReplayMode string

const (
	ReplaySafe      ReplayMode = "safe"      // 只读工具 (如 read): 重启后可安全重跑
	ReplayInterrupt ReplayMode = "interrupt" // 有副作用工具 (如 bash, edit, write): 重启后不重复执行，向模型报告已中断
)

// ReplayableTool 支持重放策略声明的工具契约接口
type ReplayableTool interface {
	Tool
	ReplayMode() ReplayMode
}

// GetReplayMode 获取工具的重放策略，未声明的工具默认为安全起见的 ReplayInterrupt
func GetReplayMode(t Tool) ReplayMode {
	if rt, ok := t.(ReplayableTool); ok {
		return rt.ReplayMode()
	}
	return ReplayInterrupt
}

// Registry 线程安全的工具注册中心
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

func (r *Registry) Register(t Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[t.Name()]; exists {
		return fmt.Errorf("tool already registered: %s", t.Name())
	}
	r.tools[t.Name()] = t
	return nil
}

func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	res := make([]Tool, 0, len(names))
	for _, name := range names {
		res = append(res, r.tools[name])
	}
	return res
}

// ScopedRegistry 根据白名单裁剪出针对特定工种的子集工具箱
func (r *Registry) ScopedRegistry(allowlist []string) *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	scoped := NewRegistry()
	for _, name := range allowlist {
		if t, ok := r.tools[name]; ok {
			scoped.tools[name] = t
		}
	}
	return scoped
}
