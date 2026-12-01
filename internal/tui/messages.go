package tui

import (
	"time"

	"gp/internal/ai"

	tea "github.com/charmbracelet/bubbletea"
)

// TickMsg 30 FPS (33ms) 节流渲染时钟消息
type TickMsg time.Time

// AgentStreamDeltaMsg 某个 Agent 的流式文本 Token 差量
type AgentStreamDeltaMsg struct {
	AgentID   string
	DeltaText string
}

// AgentThinkingDeltaMsg 某个 Agent 的流式思考 Token 差量
type AgentThinkingDeltaMsg struct {
	AgentID       string
	ThinkingDelta string
}

// TurnStartMsg 标记一轮对话执行开始
type TurnStartMsg struct {
	AgentID string
	Turn    int
}

// TurnEndMsg 标记一轮对话执行结束
type TurnEndMsg struct {
	AgentID  string
	Turn     int
	Outcome  string // "completed" | "error" | "interrupted"
	Duration time.Duration
}

// ToolCallStartMsg 工具调用开始事件
type ToolCallStartMsg struct {
	AgentID  string
	CallID   string
	ToolName string
	ArgsRaw  string
}

// ToolCallEndMsg 工具调用完成事件
type ToolCallEndMsg struct {
	AgentID  string
	CallID   string
	ToolName string
	ArgsRaw  string
	Result   string
	IsError  bool
	Duration time.Duration
}

// TokenUsageMsg Token 消耗更新事件
type TokenUsageMsg struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

// ContextMetricsMsg 系统内部上下文引擎每轮实时指标（供底部 Statusline 展示）
type ContextMetricsMsg struct {
	TurnIndex            int
	StrategyMode         string
	EpochID              int
	EpochMaskedCount     int
	LedgerVersion        int
	LedgerActiveCnt      int
	LedgerSuperseded     int
	WorkingSetTokens     int64
	WorkingSetEntries    int
	GraphMatchedEntities int
	ContextBuildMs       float64
	RetrievalBuildMs     float64
	InputTokens          int64
	CacheReadTokens      int64
	CacheWriteTokens     int64
	OutputTokens         int64
	RecallCalls          int
	RestoreCalls         int
	SearchCalls          int
	// 来自 SQLite / SessionTree 的会话级权威累计值（覆盖自动压缩与 /resume 断点恢复）
	HasTotals          bool
	TotalRecallCalls   int
	TotalRestoreCalls  int
	TotalSearchCalls   int
	HasCompactionCount bool
	CompactionCount    int
}

// AgentStatusChangedMsg Agent 状态跃迁通知 (状态机变化、工具调用)
type AgentStatusChangedMsg struct {
	AgentID   string
	RoleName  string
	NewStatus string // RUNNING, DONE, FAILED, BLOCKED, REPAIR, APPROVAL
	ToolName  string
}

// AgentFlowMsg 主 Agent 与子 Agent 之间的派发与返回数据流事件
type AgentFlowMsg struct {
	ParentID  string
	ChildID   string
	Role      string
	Direction string // "dispatch" | "return"
	Payload   string
	IsError   bool
	Duration  time.Duration
}

// DAGNodeStatusMsg DAG 拓扑节点状态变更消息
type DAGNodeStatusMsg struct {
	NodeID      string
	Role        string
	Status      string // RUNNING, BLOCKED, REPAIR, DONE, APPROVAL, FAILED
	Attempt     int
	MaxAttempts int
	Output      string
	ErrorMsg    string
}

// ActiveCoroutineMsg 动态任务泳道协程生命周期变更
type ActiveCoroutineMsg struct {
	AgentID  string
	Role     string
	TaskDesc string
	Elapsed  time.Duration
	Active   bool // true: 活跃/更新; false: 结束退出
}

// UserSubmitPromptMsg 用户在输入框中提交的提示词
type UserSubmitPromptMsg struct {
	Prompt string
}

// ErrorMsg 错误通知消息
type ErrorMsg struct {
	Err error
}

// CompactionDoneMsg 上下文压缩完成通知消息
type CompactionDoneMsg struct {
	BeforeTokens int64
	AfterTokens  int64
	Err          error
}

// QuotaUpdatedMsg 异步刷新 Provider 配额/Credits 用量结果
type QuotaUpdatedMsg struct {
	Snapshot *ai.QuotaSnapshot
	Clear    bool
}

// UsageInspectMsg /usage 斜杠命令异步查询的当前厂商配额与明细结果
type UsageInspectMsg struct {
	Provider  string
	Model     string
	Snapshot  *ai.QuotaSnapshot
	Supported bool
	Err       error
}

// tickEvery creates a tea.Cmd that dispatches a TickMsg after the given duration.
func tickEvery(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}
