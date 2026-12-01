package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gp/internal/ai"
	_ "gp/internal/ai/providers/openai"
	"gp/internal/core/auth"
	"gp/internal/core/storage"
	_ "gp/plugins/qoder"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// createTestMainUIModel 为单元测试创建标准 MainUIModel 实例
func createTestMainUIModel(t *testing.T, onSubmit func(prompt string)) *MainUIModel {
	t.Helper()
	header := HeaderInfo{
		AppName:    "gp",
		Version:    "v0.1.0-alpha",
		ModelName:  "antigravity/gemini-4-argon",
		SessionID:  "sess_test",
		TokenUsage: "128 tok",
	}
	m := NewMainUIModel(header, onSubmit)
	t.Cleanup(func() {
		// 清理与测试相关的任何临时模型状态
	})
	return m
}

// TC-TUI-001: 多 Agent 缓冲隔离
func TestTUI_TC_TUI_001_BufferIsolation(t *testing.T) {
	fn := "MainUIModel.AgentBufferIsolation"
	m := createTestMainUIModel(t, nil)

	inputs := struct {
		agentA string
		deltaA string
		agentB string
		deltaB string
	}{
		agentA: "agent-a",
		deltaA: "tokA",
		agentB: "agent-b",
		deltaB: "tokB",
	}

	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: inputs.agentA, DeltaText: inputs.deltaA})
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: inputs.agentB, DeltaText: inputs.deltaB})

	bufA := m.AgentBuffer(inputs.agentA)
	bufB := m.AgentBuffer(inputs.agentB)

	if bufA == nil {
		t.Fatalf("%s(inputs=%+v): agentA buffer got nil, want non-nil", fn, inputs)
	}
	if bufB == nil {
		t.Fatalf("%s(inputs=%+v): agentB buffer got nil, want non-nil", fn, inputs)
	}

	// 验证 RawTextBuffer 隔离
	if !strings.Contains(bufA.RawTextBuffer, inputs.deltaA) {
		t.Fatalf("%s(inputs=%+v): bufA raw text got %q, want contains %q", fn, inputs, bufA.RawTextBuffer, inputs.deltaA)
	}
	if strings.Contains(bufA.RawTextBuffer, inputs.deltaB) {
		t.Fatalf("%s(inputs=%+v): bufA leaked agentB content, got %q, want not contains %q", fn, inputs, bufA.RawTextBuffer, inputs.deltaB)
	}

	if !strings.Contains(bufB.RawTextBuffer, inputs.deltaB) {
		t.Fatalf("%s(inputs=%+v): bufB raw text got %q, want contains %q", fn, inputs, bufB.RawTextBuffer, inputs.deltaB)
	}
	if strings.Contains(bufB.RawTextBuffer, inputs.deltaA) {
		t.Fatalf("%s(inputs=%+v): bufB leaked agentA content, got %q, want not contains %q", fn, inputs, bufB.RawTextBuffer, inputs.deltaA)
	}

	// 验证 Viewport 内容物理隔离
	viewA := bufA.Viewport.View()
	viewB := bufB.Viewport.View()
	if !strings.Contains(viewA, inputs.deltaA) {
		t.Fatalf("%s(inputs=%+v): bufA viewport got %q, want contains %q", fn, inputs, viewA, inputs.deltaA)
	}
	if strings.Contains(viewA, inputs.deltaB) {
		t.Fatalf("%s(inputs=%+v): bufA viewport leaked agentB content, got %q, want not contains %q", fn, inputs, viewA, inputs.deltaB)
	}
	if !strings.Contains(viewB, inputs.deltaB) {
		t.Fatalf("%s(inputs=%+v): bufB viewport got %q, want contains %q", fn, inputs, viewB, inputs.deltaB)
	}
	if strings.Contains(viewB, inputs.deltaA) {
		t.Fatalf("%s(inputs=%+v): bufB viewport leaked agentA content, got %q, want not contains %q", fn, inputs, viewB, inputs.deltaA)
	}
}

// TC-TUI-002: Tab 键环形焦点切换
func TestTUI_TC_TUI_002_TabCycling(t *testing.T) {
	fn := "MainUIModel.TabCycling"
	m := createTestMainUIModel(t, nil)

	m.EnsureAgentBuffer("scout", "ScoutRole")
	m.EnsureAgentBuffer("impl", "ImplRole")

	inputs := []struct {
		step   int
		keyMsg tea.KeyMsg
		want   string
	}{
		{step: 1, keyMsg: tea.KeyMsg{Type: tea.KeyTab}, want: "scout"},
		{step: 2, keyMsg: tea.KeyMsg{Type: tea.KeyTab}, want: "impl"},
		{step: 3, keyMsg: tea.KeyMsg{Type: tea.KeyTab}, want: PrimaryAgentID},
	}

	for _, step := range inputs {
		updated, _ := m.Update(step.keyMsg)
		m = updated.(*MainUIModel)
		got := m.ActiveTabID()
		if got != step.want {
			t.Fatalf("%s(step=%d, inputs=%+v): got activeTabID %q, want %q", fn, step.step, step.keyMsg, got, step.want)
		}
	}
}

// TC-TUI-003: Shift+Tab 逆向切焦点
func TestTUI_TC_TUI_003_ShiftTabCycling(t *testing.T) {
	fn := "MainUIModel.ShiftTabCycling"
	m := createTestMainUIModel(t, nil)

	m.EnsureAgentBuffer("scout", "ScoutRole")
	m.EnsureAgentBuffer("impl", "ImplRole")

	input := tea.KeyMsg{Type: tea.KeyShiftTab}
	want := "impl"

	updated, _ := m.Update(input)
	m = updated.(*MainUIModel)
	got := m.ActiveTabID()
	if got != want {
		t.Fatalf("%s(inputs=%+v): got activeTabID %q, want %q", fn, input, got, want)
	}
}

// TC-TUI-004: 单Tab与空Tab边界切换
func TestTUI_TC_TUI_004_SingleOrEmptyTabBoundary(t *testing.T) {
	fn := "MainUIModel.SingleOrEmptyTabBoundary"

	tests := []struct {
		name       string
		setupModel func(m *MainUIModel)
		inputKey   tea.KeyMsg
		wantTab    string
	}{
		{
			name: "single_tab_next",
			setupModel: func(m *MainUIModel) {
				// 仅有默认的 PrimaryAgentID Tab
			},
			inputKey: tea.KeyMsg{Type: tea.KeyTab},
			wantTab:  PrimaryAgentID,
		},
		{
			name: "single_tab_prev",
			setupModel: func(m *MainUIModel) {
				// 仅有默认的 PrimaryAgentID Tab
			},
			inputKey: tea.KeyMsg{Type: tea.KeyShiftTab},
			wantTab:  PrimaryAgentID,
		},
		{
			name: "empty_tab_next",
			setupModel: func(m *MainUIModel) {
				m.tabIDs = []string{}
				m.activeTabID = ""
			},
			inputKey: tea.KeyMsg{Type: tea.KeyTab},
			wantTab:  "",
		},
		{
			name: "empty_tab_prev",
			setupModel: func(m *MainUIModel) {
				m.tabIDs = []string{}
				m.activeTabID = ""
			},
			inputKey: tea.KeyMsg{Type: tea.KeyShiftTab},
			wantTab:  "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := createTestMainUIModel(t, nil)
			tc.setupModel(m)

			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%s(inputs=%+v): unexpected panic: %v, want graceful handling", fn, tc.name, r)
				}
			}()

			updated, _ := m.Update(tc.inputKey)
			res := updated.(*MainUIModel)
			got := res.ActiveTabID()
			if got != tc.wantTab {
				t.Fatalf("%s(inputs=%+v): activeTabID got %q, want %q", fn, tc.name, got, tc.wantTab)
			}
		})
	}
}

// TC-TUI-005: 30 FPS 刷新时钟调度
func TestTUI_TC_TUI_005_FPSSafety(t *testing.T) {
	fn := "MainUIModel.FPSSafety"
	m := createTestMainUIModel(t, nil)

	initCmd := m.Init()
	if initCmd == nil {
		t.Fatalf("%s(Init): got nil tea.Cmd, want non-nil batch command", fn)
	}

	tickInput := TickMsg(time.Now())
	updated, nextCmd := m.Update(tickInput)
	if updated == nil {
		t.Fatalf("%s(inputs=%+v): got nil model, want non-nil", fn, tickInput)
	}
	if nextCmd == nil {
		t.Fatalf("%s(inputs=%+v): got nil next tick cmd, want non-nil tea.Cmd", fn, tickInput)
	}
}

// TC-TUI-006: 动态任务泳道增删
func TestTUI_TC_TUI_006_ActiveTrayAddRemove(t *testing.T) {
	fn := "ActiveTrayModel.UpdateCoroutine"
	tray := NewActiveTrayModel()

	// 初始检查
	initialRender := tray.Render(80)
	wantPlaceholder := "No active background coroutines"
	if !strings.Contains(initialRender, wantPlaceholder) {
		t.Fatalf("%s(initial): rendered output %q does not contain want placeholder %q", fn, initialRender, wantPlaceholder)
	}

	// 1. 投递活跃协程 coroutine1
	addMsg := ActiveCoroutineMsg{
		AgentID:  "coroutine1",
		Role:     "Scout",
		TaskDesc: "reading AST symbols",
		Elapsed:  600 * time.Millisecond,
		Active:   true,
	}
	tray.UpdateCoroutine(addMsg)

	if got, want := len(tray.order), 1; got != want {
		t.Fatalf("%s(inputs=%+v): tray order length got %d, want %d", fn, addMsg, got, want)
	}
	if got, want := tray.order[0], "coroutine1"; got != want {
		t.Fatalf("%s(inputs=%+v): tray order[0] got %q, want %q", fn, addMsg, got, want)
	}
	renderedAdd := tray.Render(80)
	if !strings.Contains(renderedAdd, "[Scout]") || !strings.Contains(renderedAdd, "reading AST symbols") {
		t.Fatalf("%s(inputs=%+v): rendered output %q does not contain Scout info", fn, addMsg, renderedAdd)
	}

	// 2. 投递注销协程 coroutine1
	removeMsg := ActiveCoroutineMsg{
		AgentID: "coroutine1",
		Active:  false,
	}
	tray.UpdateCoroutine(removeMsg)

	if got, want := len(tray.order), 0; got != want {
		t.Fatalf("%s(inputs=%+v): tray order length got %d, want %d", fn, removeMsg, got, want)
	}
	renderedRemove := tray.Render(80)
	if !strings.Contains(renderedRemove, wantPlaceholder) {
		t.Fatalf("%s(inputs=%+v): rendered output %q does not contain placeholder %q", fn, removeMsg, renderedRemove, wantPlaceholder)
	}
}

// TC-TUI-007: 极小终端窗口缩放保护
func TestTUI_TC_TUI_007_WindowResizeClampProtection(t *testing.T) {
	fn := "MainUIModel.WindowResize"

	tests := []struct {
		name      string
		sizeMsg   tea.WindowSizeMsg
		wantLeftW int
		wantBodyH int
	}{
		{
			name:      "small_clamp_30x10",
			sizeMsg:   tea.WindowSizeMsg{Width: 30, Height: 10},
			wantLeftW: 20,
			wantBodyH: 5,
		},
		{
			name:      "extreme_clamp_10x5",
			sizeMsg:   tea.WindowSizeMsg{Width: 10, Height: 5},
			wantLeftW: 20,
			wantBodyH: 5,
		},
		{
			name:      "standard_120x40",
			sizeMsg:   tea.WindowSizeMsg{Width: 120, Height: 40},
			wantLeftW: 42,
			wantBodyH: 33, // 40 - 6 (opencode editor) - 1 (starship footer)
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := createTestMainUIModel(t, nil)
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%s(inputs=%+v): unexpected panic: %v", fn, tc.sizeMsg, r)
				}
			}()

			updated, _ := m.Update(tc.sizeMsg)
			m = updated.(*MainUIModel)

			activeBuf := m.AgentBuffer(m.ActiveTabID())
			if activeBuf == nil {
				t.Fatalf("%s(inputs=%+v): active buffer got nil, want valid buffer", fn, tc.sizeMsg)
			}
			if got, want := activeBuf.Viewport.Height, tc.wantBodyH; got != want {
				t.Fatalf("%s(inputs=%+v): viewport height got %d, want %d", fn, tc.sizeMsg, got, want)
			}

			view := m.View()
			if view == "" {
				t.Fatalf("%s(inputs=%+v): view rendered empty string, want valid layout", fn, tc.sizeMsg)
			}
		})
	}
}

// TC-TUI-008: 输入框提交与内容清空
func TestTUI_TC_TUI_008_UserInputSubmit(t *testing.T) {
	fn := "MainUIModel.UserInputSubmit"
	var receivedPrompt string

	m := createTestMainUIModel(t, func(prompt string) {
		receivedPrompt = prompt
	})

	inputPrompt := "run plan"
	m.inputArea.SetValue(inputPrompt)

	enterKey := tea.KeyMsg{Type: tea.KeyEnter}
	updated, _ := m.Update(enterKey)
	m = updated.(*MainUIModel)

	if got, want := receivedPrompt, inputPrompt; got != want {
		t.Fatalf("%s(inputs=%+v): callback prompt got %q, want %q", fn, inputPrompt, got, want)
	}

	if got, want := m.InputArea().Value(), ""; got != want {
		t.Fatalf("%s(inputs=%+v): input area value got %q, want cleared %q", fn, inputPrompt, got, want)
	}

	activeBuf := m.AgentBuffer(m.ActiveTabID())
	wantEcho := "[User]: run plan"
	if !strings.Contains(activeBuf.RawTextBuffer, wantEcho) {
		t.Fatalf("%s(inputs=%+v): active buffer raw text got %q, want contains %q", fn, inputPrompt, activeBuf.RawTextBuffer, wantEcho)
	}
}

// TC-TUI-009: 空白输入提交拦截
func TestTUI_TC_TUI_009_EmptyInputIntercept(t *testing.T) {
	fn := "MainUIModel.EmptyInputIntercept"
	var callbackInvoked bool

	m := createTestMainUIModel(t, func(prompt string) {
		callbackInvoked = true
	})

	inputPrompt := "   "
	m.inputArea.SetValue(inputPrompt)

	activeBuf := m.AgentBuffer(m.ActiveTabID())
	originalBuffer := activeBuf.RawTextBuffer

	enterKey := tea.KeyMsg{Type: tea.KeyEnter}
	updated, _ := m.Update(enterKey)
	m = updated.(*MainUIModel)

	if callbackInvoked {
		t.Fatalf("%s(inputs=%q): callback was unexpectedly invoked, want not invoked", fn, inputPrompt)
	}

	currentBuffer := m.AgentBuffer(m.ActiveTabID()).RawTextBuffer
	if got, want := currentBuffer, originalBuffer; got != want {
		t.Fatalf("%s(inputs=%q): buffer content changed, got %q, want %q", fn, inputPrompt, got, want)
	}
}

// TC-TUI-010: 独立视口上下滚动
func TestTUI_TC_TUI_010_ViewportIndependentScroll(t *testing.T) {
	fn := "MainUIModel.ViewportIndependentScroll"
	m := createTestMainUIModel(t, nil)
	m.EnsureAgentBuffer("sub", "SubAgent")

	// 给 main Tab 注入 100 行输出
	var lines strings.Builder
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&lines, "Line %03d: output log entry\n", i)
	}
	_, _ = m.Update(AgentStreamDeltaMsg{
		AgentID:   PrimaryAgentID,
		DeltaText: lines.String(),
	})

	mainBuf := m.AgentBuffer(PrimaryAgentID)
	subBuf := m.AgentBuffer("sub")

	initMainYOffset := mainBuf.Viewport.YOffset
	initSubYOffset := subBuf.Viewport.YOffset
	if initSubYOffset != 0 {
		t.Fatalf("%s(init): subBuf initial YOffset got %d, want 0", fn, initSubYOffset)
	}

	// 1. KeyUp (-1)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = updated.(*MainUIModel)
	if got, want := mainBuf.Viewport.YOffset, initMainYOffset-1; got != want {
		t.Fatalf("%s(KeyUp): mainBuf YOffset got %d, want %d", fn, got, want)
	}
	if got, want := subBuf.Viewport.YOffset, 0; got != want {
		t.Fatalf("%s(KeyUp): subBuf YOffset got %d, want %d", fn, got, want)
	}

	// 2. KeyDown (+1)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(*MainUIModel)
	if got, want := mainBuf.Viewport.YOffset, initMainYOffset; got != want {
		t.Fatalf("%s(KeyDown): mainBuf YOffset got %d, want %d", fn, got, want)
	}
	if got, want := subBuf.Viewport.YOffset, 0; got != want {
		t.Fatalf("%s(KeyDown): subBuf YOffset got %d, want %d", fn, got, want)
	}

	// 3. KeyPgUp (-5)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	m = updated.(*MainUIModel)
	if got, want := mainBuf.Viewport.YOffset, initMainYOffset-5; got != want {
		t.Fatalf("%s(KeyPgUp): mainBuf YOffset got %d, want %d", fn, got, want)
	}
	if got, want := subBuf.Viewport.YOffset, 0; got != want {
		t.Fatalf("%s(KeyPgUp): subBuf YOffset got %d, want %d", fn, got, want)
	}

	// 4. KeyPgDown (+5)
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	_ = updated.(*MainUIModel)
	if got, want := mainBuf.Viewport.YOffset, initMainYOffset; got != want {
		t.Fatalf("%s(KeyPgDown): mainBuf YOffset got %d, want %d", fn, got, want)
	}
	if got, want := subBuf.Viewport.YOffset, 0; got != want {
		t.Fatalf("%s(KeyPgDown): subBuf YOffset got %d, want %d", fn, got, want)
	}
}

// TC-TUI-011: Ctrl+C 退出事件捕获
func TestTUI_TC_TUI_011_CtrlCQuit(t *testing.T) {
	fn := "MainUIModel.CtrlCQuit"
	m := createTestMainUIModel(t, nil)

	input := tea.KeyMsg{Type: tea.KeyCtrlC}
	_, cmd := m.Update(input)

	if cmd == nil {
		t.Fatalf("%s(inputs=%+v): got nil cmd, want tea.Quit", fn, input)
	}

	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("%s(inputs=%+v): got msg type %T, want tea.QuitMsg", fn, input, msg)
	}
}

// Table-Driven 6 种状态徽标渲染用例测试
func TestTUI_DAGTree_BadgeRendering_TableDriven(t *testing.T) {
	fn := "WorkflowTreeModel.renderBadge"
	tree := NewWorkflowTreeModel()

	tests := []struct {
		name    string
		input   DAGNodeItem
		wantSub string
		wantErr error
		remark  string
	}{
		{
			name:    "badge_running",
			input:   DAGNodeItem{Status: "RUNNING"},
			wantSub: "[RUNNING]",
			wantErr: nil,
			remark:  "正向",
		},
		{
			name:    "badge_blocked",
			input:   DAGNodeItem{Status: "BLOCKED"},
			wantSub: "⏸ [BLOCKED]",
			wantErr: nil,
			remark:  "正向",
		},
		{
			name:    "badge_waiting_alias",
			input:   DAGNodeItem{Status: "WAITING"},
			wantSub: "⏸ [BLOCKED]",
			wantErr: nil,
			remark:  "别名兼容",
		},
		{
			name:    "badge_repair_with_attempts",
			input:   DAGNodeItem{Status: "REPAIR", Attempt: 1, MaxAttempts: 3},
			wantSub: "↻ [REPAIR: 1/3]",
			wantErr: nil,
			remark:  "边界",
		},
		{
			name:    "badge_repair_no_max",
			input:   DAGNodeItem{Status: "REPAIR", Attempt: 1, MaxAttempts: 0},
			wantSub: "↻ [REPAIR]",
			wantErr: nil,
			remark:  "缺省边界",
		},
		{
			name:    "badge_done",
			input:   DAGNodeItem{Status: "DONE"},
			wantSub: "✓ [DONE]",
			wantErr: nil,
			remark:  "正向",
		},
		{
			name:    "badge_success_alias",
			input:   DAGNodeItem{Status: "SUCCESS"},
			wantSub: "✓ [DONE]",
			wantErr: nil,
			remark:  "别名兼容",
		},
		{
			name:    "badge_approval",
			input:   DAGNodeItem{Status: "APPROVAL"},
			wantSub: "⚠ [APPROVAL]",
			wantErr: nil,
			remark:  "正向",
		},
		{
			name:    "badge_failed",
			input:   DAGNodeItem{Status: "FAILED"},
			wantSub: "✗ [FAILED]",
			wantErr: nil,
			remark:  "异常",
		},
		{
			name:    "badge_unknown_fallback",
			input:   DAGNodeItem{Status: "UNKNOWN_STATE"},
			wantSub: "[UNKNOWN_STATE]",
			wantErr: nil,
			remark:  "容错分支",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Helper()
			got := tree.renderBadge(&tc.input)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("%s(inputs=%+v): got %q, want substring %q", fn, tc.input, got, tc.wantSub)
			}
		})
	}
}

// TestTUI_DAGTree_RenderTree_Integration 验证整树渲染集成
func TestTUI_DAGTree_RenderTree_Integration(t *testing.T) {
	fn := "WorkflowTreeModel.Render"
	tree := NewWorkflowTreeModel()
	tree.SetWorkflowName("Feature DAG")

	tree.AddOrUpdateNode(DAGNodeStatusMsg{NodeID: "t1", Role: "Scout", Status: "RUNNING"})
	tree.AddOrUpdateNode(DAGNodeStatusMsg{NodeID: "t2", Role: "Planner", Status: "DONE"})
	tree.AddOrUpdateNode(DAGNodeStatusMsg{NodeID: "t3", Role: "Repairer", Status: "REPAIR", Attempt: 2, MaxAttempts: 3})
	tree.AddOrUpdateNode(DAGNodeStatusMsg{NodeID: "t4", Role: "Reviewer", Status: "FAILED", ErrorMsg: "syntax error"})

	output := tree.Render(45, 20)
	for _, want := range []string{"Feature DAG", "Scout", "[RUNNING]", "Planner", "[DONE]", "↻ [REPAIR: 2/3]", "syntax error"} {
		if !strings.Contains(output, want) {
			t.Fatalf("%s: rendered tree output missing %q, got:\n%s", fn, want, output)
		}
	}
}

// TestTUI_AgentStatusChangedMsg 验证 Agent 状态变更消息更新
func TestTUI_AgentStatusChangedMsg(t *testing.T) {
	fn := "MainUIModel.AgentStatusChangedMsg"
	m := createTestMainUIModel(t, nil)

	msg := AgentStatusChangedMsg{
		AgentID:   "sub-1",
		RoleName:  "Worker",
		NewStatus: "RUNNING",
		ToolName:  "bash",
	}
	_, _ = m.Update(msg)

	buf := m.AgentBuffer("sub-1")
	if buf == nil {
		t.Fatalf("%s(inputs=%+v): buffer got nil, want non-nil", fn, msg)
	}
	if got, want := buf.Status, "RUNNING"; got != want {
		t.Fatalf("%s(inputs=%+v): status got %q, want %q", fn, msg, got, want)
	}
	if got, want := buf.ActiveTool, "bash"; got != want {
		t.Fatalf("%s(inputs=%+v): tool got %q, want %q", fn, msg, got, want)
	}
}

// TestTUI_ErrorMsg 验证 ErrorMsg 写入活动缓冲
func TestTUI_ErrorMsg(t *testing.T) {
	fn := "MainUIModel.ErrorMsg"
	m := createTestMainUIModel(t, nil)

	errInput := errors.New("critical pipeline failure")
	_, _ = m.Update(ErrorMsg{Err: errInput})

	activeBuf := m.AgentBuffer(m.ActiveTabID())
	wantText := "critical pipeline failure"
	if !strings.Contains(activeBuf.RawTextBuffer, wantText) {
		t.Fatalf("%s(inputs=%v): buffer got %q, want contains %q", fn, errInput, activeBuf.RawTextBuffer, wantText)
	}
}

// 兼容别名映射，确保现有调用完全兼容
func TestTUI_AgentViewBufferIsolation(t *testing.T) { TestTUI_TC_TUI_001_BufferIsolation(t) }
func TestTUI_TabCycling(t *testing.T)               { TestTUI_TC_TUI_002_TabCycling(t) }
func TestTUI_ActiveTray(t *testing.T)               { TestTUI_TC_TUI_006_ActiveTrayAddRemove(t) }
func TestTUI_WindowResize(t *testing.T)             { TestTUI_TC_TUI_007_WindowResizeClampProtection(t) }
func TestTUI_FPSSafety(t *testing.T)                { TestTUI_TC_TUI_005_FPSSafety(t) }
func TestTUI_UserInput(t *testing.T)                { TestTUI_TC_TUI_008_UserInputSubmit(t) }
func TestTUI_ScrollAndKeys(t *testing.T)            { TestTUI_TC_TUI_010_ViewportIndependentScroll(t) }
func TestTUI_ZeroBufferSafety(t *testing.T)         { TestTUI_TC_TUI_004_SingleOrEmptyTabBoundary(t) }
func TestTUI_DAGTreeStatusBadges(t *testing.T)      { TestTUI_DAGTree_BadgeRendering_TableDriven(t) }

// ── pi-tidy + pi-zentui 新架构专项测试 ──────────────────────────────────────

func TestTUI_PiTidy_TurnAndToolGroupFolding(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	_, _ = m.Update(UserSubmitPromptMsg{Prompt: "inspect repo"})
	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID, Turn: 0})
	_, _ = m.Update(AgentThinkingDeltaMsg{AgentID: PrimaryAgentID, ThinkingDelta: "checking files first"})
	_, _ = m.Update(ToolCallStartMsg{AgentID: PrimaryAgentID, CallID: "c1", ToolName: "bash", ArgsRaw: `{"command":"git status"}`})
	_, _ = m.Update(ToolCallEndMsg{AgentID: PrimaryAgentID, CallID: "c1", ToolName: "bash", ArgsRaw: `{"command":"git status"}`, Result: "clean\n", Duration: 120 * time.Millisecond})
	_, _ = m.Update(ToolCallStartMsg{AgentID: PrimaryAgentID, CallID: "c2", ToolName: "read", ArgsRaw: `{"path":"go.mod"}`})
	_, _ = m.Update(ToolCallEndMsg{AgentID: PrimaryAgentID, CallID: "c2", ToolName: "read", ArgsRaw: `{"path":"go.mod"}`, Result: "module gp\n", Duration: 50 * time.Millisecond})
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: PrimaryAgentID, DeltaText: "All clean with `go.mod` and #89b4fa."})
	_, _ = m.Update(TurnEndMsg{AgentID: PrimaryAgentID, Turn: 0, Outcome: "completed"})

	view := m.View()
	// 1. User message framed
	if !strings.Contains(view, "inspect repo") {
		t.Fatalf("expected user prompt in view, got:\n%s", view)
	}
	// 2. Settled turn folded into summary line
	if !strings.Contains(view, "▸ took") || !strings.Contains(view, "2 calls") {
		t.Fatalf("expected folded turn summary line (▸ took ... 2 calls), got:\n%s", view)
	}
	// 3. Final reply framed with rounded corners & model name
	if !strings.Contains(view, "╭") || !strings.Contains(view, "gemini-4-argon") || !strings.Contains(view, "╰") {
		t.Fatalf("expected rounded final reply frame with model name, got:\n%s", view)
	}
	// 4. Ctrl+O expands all turns & tool groups
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	expandedView := m.View()
	if !strings.Contains(expandedView, "▾ took") || !strings.Contains(expandedView, "▾ 2 calls") {
		t.Fatalf("expected expanded turn & tool group after Ctrl+O, got:\n%s", expandedView)
	}
	// 5. Ctrl+T toggles thinking box
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	thinkView := m.View()
	if !strings.Contains(thinkView, "checking files first") {
		t.Fatalf("expected thinking content after Ctrl+T, got:\n%s", thinkView)
	}
}

func TestTUI_PiTidy_SplitDiffAndRuledCodeBlocks(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	// Split diff at wide width
	split := RenderSplitDiff("line1\noldValue\nline3", "line1\nnewValue\nline3", 90, 20, true, 72, th)
	joined := strings.Join(split, "\n")
	if !strings.Contains(joined, "oldValue") || !strings.Contains(joined, "newValue") || !strings.Contains(joined, "│") {
		t.Fatalf("expected split diff with old/new panes, got:\n%s", joined)
	}

	// Narrow width falls back to unified diff
	unified := RenderSplitDiff("oldValue", "newValue", 50, 20, true, 72, th)
	uJoined := strings.Join(unified, "\n")
	if !strings.Contains(uJoined, "- ") || !strings.Contains(uJoined, "+ ") {
		t.Fatalf("expected unified diff fallback at narrow width, got:\n%s", uJoined)
	}

	// Ruled code blocks + hex swatches
	md := RenderMarkdownWithCodeBlocks("Color #89b4fa:\n```go\nfmt.Println(1)\n```", 60, th, cfg, th.Accent, true)
	mdJoined := strings.Join(md, "\n")
	if !strings.Contains(mdJoined, "● #89b4fa") {
		t.Fatalf("expected hex swatch ● #89b4fa, got:\n%s", mdJoined)
	}
	if !strings.Contains(mdJoined, "go") || !strings.Contains(mdJoined, "fmt.Println(1)") {
		t.Fatalf("expected ruled code block in markdown output, got:\n%s", mdJoined)
	}
}

func TestTUI_PiZentui_EditorWorkingLineAndFooter(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID, Turn: 0})
	_, _ = m.Update(ToolCallStartMsg{AgentID: PrimaryAgentID, CallID: "c1", ToolName: "bash", ArgsRaw: `{"command":"go test"}`})
	_, _ = m.Update(TokenUsageMsg{InputTokens: 1200, OutputTokens: 350, TotalTokens: 1550})

	view := ansi.Strip(m.View())
	if !strings.Contains(view, "Running…") || !strings.Contains(view, "(bash)") {
		t.Fatalf("expected working line embedded in opencode editor border, got:\n%s", view)
	}
	if !strings.Contains(view, "ctx: 1.6k/1.00M") || !strings.Contains(view, "↑1.2k ↓350") {
		t.Fatalf("expected starship footer metrics, got:\n%s", view)
	}

	// Test /zentui preset minimalist
	m.inputArea.SetValue("/zentui preset minimalist")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := m.Config().EditorStyle; got != "minimalist" {
		t.Fatalf("expected minimalist editor style after /zentui preset, got %q", got)
	}
	if got := m.Config().FooterStyle; got != "hidden" {
		t.Fatalf("expected hidden footer style after /zentui preset minimalist, got %q", got)
	}
}

func TestTUI_FooterQuotaUsedTotalAndOrgFallback(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// 默认无配额且 CostUSD=0：不展示无意义的 "$0.00"
	view0 := ansi.Strip(m.View())
	if strings.Contains(view0, "$0.00") {
		t.Fatalf("expected dead $0.00 to be hidden when no quota or cost, got:\n%s", view0)
	}

	// 1. 个人 Credits 配额：显示 used/total cr
	_, _ = m.Update(QuotaUpdatedMsg{Snapshot: &ai.QuotaSnapshot{
		Provider:  "qoder",
		Unit:      "cr",
		Used:      120,
		Total:     2000,
		Remaining: 1880,
		Buckets: []ai.QuotaBucket{
			{Name: "套餐内 Credits", Kind: "plan", Used: 100, Total: 1500, Remaining: 1400, Available: true},
			{Name: "资源包", Kind: "pack", Used: 20, Total: 500, Remaining: 480, Available: true, ExpiresAt: "2026-12-31"},
			{Name: "组织共享池", Kind: "shared", Used: 300, Total: 5000, Remaining: 4700, Available: true},
		},
	}})
	viewPersonal := ansi.Strip(m.View())
	if !strings.Contains(viewPersonal, "120/2000 cr") {
		t.Fatalf("expected personal quota 120/2000 cr in footer, got:\n%s", viewPersonal)
	}

	// 2. 个人额度为 0 回退组织共享池：显示 org used/total cr
	_, _ = m.Update(QuotaUpdatedMsg{Snapshot: &ai.QuotaSnapshot{
		Provider:  "qoder",
		Label:     "org",
		Unit:      "cr",
		Used:      250,
		Total:     2000,
		Remaining: 1750,
		Source:    "https://openapi.qoder.com.cn/api/v2/quota/usage",
		Buckets: []ai.QuotaBucket{
			{Name: "套餐内 Credits", Kind: "plan", Used: 500, Total: 500, Remaining: 0, Available: true},
			{Name: "组织共享池", Kind: "shared", Used: 250, Total: 2000, Remaining: 1750, Available: true},
		},
	}})
	viewOrg := ansi.Strip(m.View())
	if !strings.Contains(viewOrg, "org 250/2000 cr") {
		t.Fatalf("expected org shared pool quota in footer, got:\n%s", viewOrg)
	}

	// 2.5 /usage 命令：通过抽象 handler 实时拉取并展示个人包与组织共享池分桶明细
	m.SetUsageInspectHandler(func(ctx context.Context) (string, string, *ai.QuotaSnapshot, bool, error) {
		return "qoder", "qmodel_latest", m.footer.QuotaSnapshotCopy(), true, nil
	})
	m.inputArea.SetValue("/usage")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.pendingCmd == nil {
		t.Fatalf("expected async pendingCmd for /usage command")
	}
	cmd := m.pendingCmd
	m.pendingCmd = nil
	resMsg := cmd()
	_, _ = m.Update(resMsg)
	viewUsage := ansi.Strip(m.View())
	for _, want := range []string{"╭─", "Usage ·", "qoder/qmodel_latest", "org 250/2000 cr", "[个人]", "套餐内 Credits", "[组织池]", "组织共享池", "█", "/api/v2/quota/usage"} {
		if !strings.Contains(viewUsage, want) {
			t.Fatalf("expected /usage card output to contain %q, got:\n%s", want, viewUsage)
		}
	}
	if strings.Contains(viewUsage, "Querying current provider") {
		t.Fatalf("expected no stale querying placeholder text above card, got:\n%s", viewUsage)
	}

	// 2.6 不支持配额查询的厂商（如 openai）：优雅提示未提供接口但展示会话 Token
	m.SetUsageInspectHandler(func(ctx context.Context) (string, string, *ai.QuotaSnapshot, bool, error) {
		return "openai", "gpt-4o", nil, false, nil
	})
	m.inputArea.SetValue("/usage")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.pendingCmd == nil {
		t.Fatalf("expected async pendingCmd for unsupported /usage command")
	}
	cmd2 := m.pendingCmd
	m.pendingCmd = nil
	_, _ = m.Update(cmd2())
	viewUnsupported := ansi.Strip(m.View())
	if !strings.Contains(viewUnsupported, "openai/gpt-4o") || !strings.Contains(viewUnsupported, "未提供账户配额") {
		t.Fatalf("expected graceful unsupported /usage card for openai, got:\n%s", viewUnsupported)
	}

	// 3. 无限额组织池
	_, _ = m.Update(QuotaUpdatedMsg{Snapshot: &ai.QuotaSnapshot{Label: "org", Unit: "cr", Used: 42, Unlimited: true}})
	viewUnlim := ansi.Strip(m.View())
	if !strings.Contains(viewUnlim, "org 42/∞ cr") {
		t.Fatalf("expected unlimited org quota in footer, got:\n%s", viewUnlim)
	}

	// 4. 切换到非配额厂商时清空底部状态栏
	_, _ = m.Update(QuotaUpdatedMsg{Clear: true})
	footerCleared := ansi.Strip(m.footer.Render(100, m.theme, m.config))
	if strings.Contains(footerCleared, "cr") || strings.Contains(footerCleared, "$0.00") {
		t.Fatalf("expected cleared quota in footer, got:\n%s", footerCleared)
	}
}

func TestTUI_ThinkingAnimationShimmerAndTailPreview(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	// 1. 去 emoji：ThinkingIcon 应返回克制的几何符号 ◇
	if ic := ThinkingIcon(true); ic != "◇" {
		t.Fatalf("expected monochrome geometric thinking icon ◇, got %q", ic)
	}

	// 2. 对称回弹星芒序列（ping-pong）
	frames := WorkingSpinners["claude-inspired"]
	if len(frames) < 10 || frames[0] != "·" || frames[5] != "✽" || frames[len(frames)-1] != "✢" {
		t.Fatalf("expected ping-pong claude-inspired frames, got %v", frames)
	}

	// 3. Shimmer 文字保留完整字符内容
	shimmer := ansi.Strip(RenderShimmerText("Thinking…", th.Muted, th.Thinking, 12, true))
	if shimmer != "Thinking…" {
		t.Fatalf("expected shimmer text to preserve runes, got %q", shimmer)
	}

	// 4. 思考进行中应展示 Focus Stage 圆角卡片 + 呼吸点（超过 3 行时尾部滚动并带 … 前缀），结束后收束为 ◇ thought + 开头摘要
	st := &TurnStep{
		Kind:           "thinking",
		Thinking:       "First sentence about project layout and initial hypothesis, then diving deeper into the final root cause of the bug",
		ThinkStartedAt: time.Now().Add(-1500 * time.Millisecond),
	}
	pulse := RenderBreathingDot(th.BorderMuted, th.Thinking, 10)
	liveLines := renderThinkingStep(st, 60, th, cfg, true, pulse)
	livePlain := ansi.Strip(strings.Join(liveLines, "\n"))
	if !strings.Contains(livePlain, "●") || !strings.Contains(livePlain, "thinking") || !strings.Contains(livePlain, "╭") {
		t.Fatalf("expected Focus Stage card with breathing dot and thinking label while active, got:\n%s", livePlain)
	}
	if !strings.Contains(livePlain, "First sentence") || !strings.Contains(livePlain, "of the bug") {
		t.Fatalf("expected thinking content in Focus Stage card, got:\n%s", livePlain)
	}

	// 超过 3 行时自动截取尾部 3 行并加 … 前缀
	longStep := &TurnStep{
		Kind:           "thinking",
		Thinking:       strings.Repeat("word ", 50) + "final tail insight",
		ThinkStartedAt: time.Now().Add(-2 * time.Second),
	}
	longLivePlain := ansi.Strip(strings.Join(renderThinkingStep(longStep, 60, th, cfg, true, pulse), "\n"))
	if !strings.Contains(longLivePlain, "… ") || !strings.Contains(longLivePlain, "final tail insight") {
		t.Fatalf("expected tail-scrolling Focus Stage preview with ellipsis for >3 lines, got:\n%s", longLivePlain)
	}

	st.ThinkDur = 2 * time.Second
	doneLines := renderThinkingStep(st, 60, th, cfg, false, pulse)
	donePlain := ansi.Strip(strings.Join(doneLines, "\n"))
	if !strings.Contains(donePlain, "◇ thought") || !strings.Contains(donePlain, "First sentence") {
		t.Fatalf("expected settled ◇ thought header with head preview when done, got:\n%s", donePlain)
	}

	// 5. Phase 阶段切换：Connecting -> Thinking -> Tool -> Writing
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID})
	if m.working.Phase != "connecting" || m.working.TaskDesc != "Connecting…" {
		t.Fatalf("expected connecting phase on TurnStart, got phase=%q desc=%q", m.working.Phase, m.working.TaskDesc)
	}
	_, _ = m.Update(AgentThinkingDeltaMsg{AgentID: PrimaryAgentID, ThinkingDelta: "analyzing architecture"})
	if m.working.Phase != "thinking" || m.working.TaskDesc != "Thinking…" {
		t.Fatalf("expected thinking phase on AgentThinkingDelta, got phase=%q desc=%q", m.working.Phase, m.working.TaskDesc)
	}
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: PrimaryAgentID, DeltaText: "Here is the answer."})
	if m.working.Phase != "writing" || m.working.TaskDesc != "Writing…" {
		t.Fatalf("expected writing phase on AgentStreamDelta, got phase=%q desc=%q", m.working.Phase, m.working.TaskDesc)
	}
}

func TestTUI_MouseClickFoldedTurnAfterMultilineBanner(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	// 插入多行启动欢迎页（此前会因未按 \n 拆行导致 HitRegion 行号偏移十几行，折叠项点不开）
	m.ShowStartupBanner(StartupSummary{
		Version:   "v0.1.0",
		ModelName: "test-model",
		Tools:     []string{"bash", "read", "edit"},
	})

	buf := m.AgentBuffer(PrimaryAgentID)
	buf.Transcript.AddUserMessage("check files", time.Now())
	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID})
	_, _ = m.Update(ToolCallStartMsg{AgentID: PrimaryAgentID, CallID: "c1", ToolName: "read", ArgsRaw: `{"path":"a.go"}`})
	_, _ = m.Update(ToolCallEndMsg{AgentID: PrimaryAgentID, CallID: "c1", ToolName: "read", Result: "ok", Duration: 120 * time.Millisecond})
	_, _ = m.Update(ToolCallStartMsg{AgentID: PrimaryAgentID, CallID: "c2", ToolName: "read", ArgsRaw: `{"path":"b.go"}`})
	_, _ = m.Update(ToolCallEndMsg{AgentID: PrimaryAgentID, CallID: "c2", ToolName: "read", Result: "ok", Duration: 80 * time.Millisecond})
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: PrimaryAgentID, DeltaText: "Done."})
	_, _ = m.Update(TurnEndMsg{AgentID: PrimaryAgentID, Outcome: "completed"})

	// 找到视口中折叠摘要行 `▸ took` 所在的屏幕 Y 坐标
	vpLines := strings.Split(ansi.Strip(buf.Viewport.View()), "\n")
	turnY := -1
	for i, line := range vpLines {
		if strings.Contains(line, "▸ took") {
			turnY = i
			break
		}
	}
	if turnY < 0 {
		t.Fatalf("expected folded turn summary line '▸ took' in viewport, got:\n%s", strings.Join(vpLines, "\n"))
	}

	// 点击折叠的 Turn 摘要行（Press + Release，无拖动）-> 应展开 Turn
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: 4, Y: turnY})
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease, X: 4, Y: turnY})
	vpAfterTurn := ansi.Strip(buf.Viewport.View())
	if !strings.Contains(vpAfterTurn, "▾ took") {
		t.Fatalf("expected folded turn to expand on mouse click at Y=%d, got:\n%s", turnY, vpAfterTurn)
	}

	// 再找到折叠的工具组行 `▸ 2 calls` 并点击 -> 应展开工具组
	vpLines2 := strings.Split(vpAfterTurn, "\n")
	groupY := -1
	for i, line := range vpLines2 {
		if strings.Contains(line, "▸ 2 calls") {
			groupY = i
			break
		}
	}
	if groupY < 0 {
		t.Fatalf("expected folded tool group '▸ 2 calls' after expanding turn, got:\n%s", vpAfterTurn)
	}
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: 6, Y: groupY})
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease, X: 6, Y: groupY})
	vpAfterGroup := ansi.Strip(buf.Viewport.View())
	if !strings.Contains(vpAfterGroup, "▾ 2 calls") {
		t.Fatalf("expected folded tool group to expand on mouse click at Y=%d, got:\n%s", groupY, vpAfterGroup)
	}
}

func TestTUI_SchemeBA_TreeAndFocusStage(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()
	tr := NewTranscript("gemini-4-argon", "antigravity")

	tr.StartTurn(cfg)
	tr.AppendThinkingDelta("The user is asking me to investigate visibility state in the transcript renderer.", cfg)
	tr.StartToolCall("c1", "read", `{"path":"internal/tui/transcript.go"}`, cfg)
	tr.FinishToolCall("c1", "read", `{"path":"internal/tui/transcript.go"}`, "line1\nline2\n", false, 40*time.Millisecond)
	tr.AppendThinkingDelta("Checking how the transcript renderer formats tool groups and thinking previews across terminals.", cfg)

	rendered := ansi.Strip(tr.Render(100, th, cfg, "✻"))
	if !strings.Contains(rendered, "◇ thought") || !strings.Contains(rendered, "│  │ The user is asking") {
		t.Fatalf("expected scheme B thought node with aligned vertical rail, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "└─") || !strings.Contains(rendered, "internal/tui/transcript.go") {
		t.Fatalf("expected single tool attached with └─ branch, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "1 call") {
		t.Fatalf("expected single tool not to be wrapped in '1 call' group, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "╭─ ✻ thinking") {
		t.Fatalf("expected active thinking Focus Stage card, got:\n%s", rendered)
	}

	// 测试点击 `│` 思考行展开完整思考框，点击 `└─` 单工具行展开 ToolBox
	lines := strings.Split(rendered, "\n")
	quoteY, toolY := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "│  │ The user is asking") {
			quoteY = i
		}
		if strings.Contains(l, "└─") && strings.Contains(l, "read") {
			toolY = i
		}
	}
	if quoteY < 0 || toolY < 0 {
		t.Fatalf("expected quoteY and toolY in rendered transcript:\n%s", rendered)
	}
	if !tr.HandleClickAt(quoteY, 6) {
		t.Fatalf("expected clicking quote rail line to toggle thinking")
	}
	afterThink := ansi.Strip(tr.Render(100, th, cfg, "✻"))
	if !strings.Contains(afterThink, "╭─ ◇ thought") {
		t.Fatalf("expected expanded thinking frame after click, got:\n%s", afterThink)
	}

	lines2 := strings.Split(afterThink, "\n")
	toolY2 := -1
	for i, l := range lines2 {
		if strings.Contains(l, "└─") && strings.Contains(l, "read") {
			toolY2 = i
			break
		}
	}
	if toolY2 < 0 || !tr.HandleClickAt(toolY2, 10) {
		t.Fatalf("expected clicking single tool row to expand tool box, got:\n%s", afterThink)
	}
	afterTool := ansi.Strip(tr.Render(100, th, cfg, "✻"))
	if !strings.Contains(afterTool, "line2") {
		t.Fatalf("expected expanded tool box after clicking single tool row, got:\n%s", afterTool)
	}

	// 结束后验证第 0 列对齐：▾ took / │ 导轨 / ├─ final reply 首列必须严格对齐
	tr.AppendTextDelta("All done.", cfg)
	tr.FinishTurn("completed", cfg)
	tr.Items[0].Turn.Folded = false
	settled := ansi.Strip(tr.Render(100, th, cfg, ""))
	for i, l := range strings.Split(settled, "\n") {
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, " ▾") || strings.HasPrefix(l, " │") {
			t.Fatalf("line %d should align at column 0 without leading space, got: %q\nfull:\n%s", i, l, settled)
		}
	}
	if !strings.Contains(settled, "\n├─ ") {
		t.Fatalf("expected final reply ├─ at column 0 joining │ rail, got:\n%s", settled)
	}
}

func TestTUI_SchemeBA_EdgeCases(t *testing.T) {
	th := DefaultTheme()
	cfg := DefaultUIConfig()

	// 1. 多段落换行思考（含 \n）不应撑破 Focus Stage 圆角框，且 >3 行时显示尾部 3 行并带 …
	tr := NewTranscript("gemini-4-argon", "antigravity")
	tr.StartTurn(cfg)
	tr.AppendThinkingDelta("para1\npara2\n\npara3\npara4", cfg)
	// 模拟流式尾随空白 text step：不应打断 activeThinking 判定
	tr.AppendTextDelta("\n  ", cfg)

	out := ansi.Strip(tr.Render(80, th, cfg, "✻"))
	if !strings.Contains(out, "╭─ ✻ thinking") || !strings.Contains(out, "para4") || !strings.Contains(out, "… ") {
		t.Fatalf("expected multiline active thinking framed with tail preview despite trailing whitespace text step, got:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "para") && !strings.HasSuffix(strings.TrimRight(line, " "), "│") {
			t.Fatalf("expected every framed thinking line to close with right border │, got line: %q", line)
		}
	}

	// 2. 极窄宽度 (20 列) 下不得超出 width 导致折行错乱
	trNarrow := NewTranscript("gemini-4-argon", "antigravity")
	trNarrow.StartTurn(cfg)
	trNarrow.AppendThinkingDelta("investigating narrow terminal edge case with long_unbroken_identifier_token", cfg)
	trNarrow.StartToolCall("c1", "read", `{"path":"internal/tui/transcript.go"}`, cfg)
	trNarrow.FinishToolCall("c1", "read", `{"path":"internal/tui/transcript.go"}`, "ok", false, 10*time.Millisecond)
	trNarrow.StartToolCall("c2", "bash", `{"command":"git status -sb"}`, cfg)
	trNarrow.FinishToolCall("c2", "bash", `{"command":"git status -sb"}`, "clean", false, 10*time.Millisecond)
	trNarrow.ToggleAllExpanded() // 强制展开所有群组与详情框
	trNarrow.Items[0].Turn.Folded = false

	narrowOut := ansi.Strip(trNarrow.Render(20, th, cfg, "✻"))
	for i, line := range strings.Split(narrowOut, "\n") {
		if w := ansi.StringWidth(line); w > 20 {
			t.Fatalf("line %d exceeds narrow width 20 (got %d): %q\nfull:\n%s", i, w, line, narrowOut)
		}
	}
}

func TestTUI_StatuslineRegisterableSegmentsAndContextMetrics(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 160, Height: 30})

	// 1. 注入系统内部上下文引擎指标 + 压缩计数
	_, _ = m.Update(TokenUsageMsg{InputTokens: 10000, OutputTokens: 2000, TotalTokens: 12000})
	_, _ = m.Update(ContextMetricsMsg{
		TurnIndex:        3,
		StrategyMode:     "hybrid",
		EpochID:          2,
		EpochMaskedCount: 7,
		LedgerVersion:    4,
		LedgerActiveCnt:  18,
		WorkingSetTokens: 1400,
		ContextBuildMs:   12,
		InputTokens:      10000,
		CacheReadTokens:  7800,
		RecallCalls:      2,
		SearchCalls:      1,
	})
	_, _ = m.Update(CompactionDoneMsg{BeforeTokens: 20000, AfterTokens: 8000})

	// 2. 注册自定义外部插件 Segment
	m.RegisterStatusSegment(StatusSegment{
		ID:       "custom_plugin",
		Side:     StatusSideRight,
		Priority: 82,
		Order:    5,
		Enabled:  true,
		Render: func(snap FooterSnapshot, th Theme, _ UIConfig) string {
			return th.Fg(th.Accent, fmt.Sprintf("mode:%s", snap.StrategyMode))
		},
	})

	wideView := ansi.Strip(m.footer.Render(180, m.theme, m.config))
	for _, want := range []string{"mode:hybrid", "T:3", "cache:78%", "ep:2(-7)", "L:v4(18)", "ws:1.4k", "recall:3", "cmp:1", "build:12ms", "ctx: 8.0k/1.00M"} {
		if !strings.Contains(wideView, want) {
			t.Fatalf("expected wide statusline to contain %q, got:\n%s", want, wideView)
		}
	}

	// 2.5 首轮零值场景（如第 1 轮尚未触发压缩/掩码，ContextBuildMs=0.4ms）也应清晰渲染 T:1 / cache:0% / ep:0 / L:v0 / build:0.4ms
	mFresh := createTestMainUIModel(t, nil)
	_, _ = mFresh.Update(ContextMetricsMsg{
		TurnIndex:      1,
		StrategyMode:   "hybrid",
		ContextBuildMs: 0.4,
		InputTokens:    18800,
	})
	freshView := ansi.Strip(mFresh.footer.Render(180, mFresh.theme, mFresh.config))
	for _, want := range []string{"T:1", "cache:0%", "ep:0", "L:v0", "build:0.4ms"} {
		if !strings.Contains(freshView, want) {
			t.Fatalf("expected turn-1 statusline to render %q, got:\n%s", want, freshView)
		}
	}

	// 2.6 自动压缩与 /resume 回填的权威累计计数（HasTotals + HasCompactionCount）应准确渲染 cmp:3 与 recall:1
	_, _ = mFresh.Update(ContextMetricsMsg{
		TurnIndex:          141,
		HasTotals:          true,
		TotalSearchCalls:   1,
		HasCompactionCount: true,
		CompactionCount:    3,
	})
	resumedView := ansi.Strip(mFresh.footer.Render(180, mFresh.theme, mFresh.config))
	for _, want := range []string{"T:141", "cmp:3", "recall:1"} {
		if !strings.Contains(resumedView, want) {
			t.Fatalf("expected resumed/auto-compacted statusline to render %q, got:\n%s", want, resumedView)
		}
	}

	// 3. 窄终端下按 Priority 自动优雅隐藏低优先级指标，保留核心 ctx 与 cache
	narrowView := ansi.Strip(m.footer.Render(56, m.theme, m.config))
	if !strings.Contains(narrowView, "ctx: 8.0k/1.00M") {
		t.Fatalf("expected narrow statusline to keep high-priority ctx, got:\n%s", narrowView)
	}
	if strings.Contains(narrowView, "build:12ms") {
		t.Fatalf("expected low-priority build segment to be dropped on narrow terminal, got:\n%s", narrowView)
	}

	// 4. /statusline 打开与 /skills /mcp 一致的交互式弹层菜单，Space 切换、Esc 关闭
	m.inputArea.SetValue("/statusline")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay.Kind != OverlayStatuslineSelect {
		t.Fatalf("expected /statusline to open OverlayStatuslineSelect, got %v", m.overlay.Kind)
	}
	ovView := ansi.Strip(m.View())
	if !strings.Contains(ovView, "Statusline Segments") || !strings.Contains(ovView, "[x] cache") {
		t.Fatalf("expected interactive statusline overlay menu, got:\n%s", ovView)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay.Kind != OverlayNone {
		t.Fatalf("expected Esc to close statusline overlay, got %v", m.overlay.Kind)
	}

	// 5. /statusline off cache -> 隐藏 cache 段；/statusline on cache -> 恢复显示
	m.inputArea.SetValue("/statusline off cache")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	afterOff := ansi.Strip(m.footer.Render(180, m.theme, m.config))
	if strings.Contains(afterOff, "cache:78%") {
		t.Fatalf("expected cache segment hidden after '/statusline off cache', got:\n%s", afterOff)
	}

	m.inputArea.SetValue("/statusline on cache")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	afterOn := ansi.Strip(m.footer.Render(180, m.theme, m.config))
	if !strings.Contains(afterOn, "cache:78%") {
		t.Fatalf("expected cache segment restored after '/statusline on cache', got:\n%s", afterOn)
	}
}

func TestTUI_MouseDragSelectionAndCopyCommands(t *testing.T) {
	var copiedText string
	origWriter := ClipboardWriter
	ClipboardWriter = func(text string) error {
		copiedText = text
		return nil
	}
	defer func() { ClipboardWriter = origWriter }()

	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID})
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: PrimaryAgentID, DeltaText: "Hello Copyable World 你好世界"})
	_, _ = m.Update(TurnEndMsg{AgentID: PrimaryAgentID, Outcome: "completed"})

	// 1. 定位渲染后的屏幕行并模拟鼠标左键拖选（Press -> Motion -> Release）
	viewLines := strings.Split(ansi.Strip(m.View()), "\n")
	targetY := -1
	targetX := -1
	for y, line := range viewLines {
		if idx := strings.Index(line, "Copyable World"); idx >= 0 {
			targetY = y
			targetX = VisibleWidth(line[:idx])
			break
		}
	}
	if targetY < 0 {
		t.Fatalf("expected rendered text 'Copyable World' in View(), got:\n%s", strings.Join(viewLines, "\n"))
	}

	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: targetX, Y: targetY})
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionMotion, X: targetX + 13, Y: targetY})
	if !m.selection.Active || !m.selection.HasRange {
		t.Fatalf("expected active selection range during mouse drag")
	}
	_, _ = m.Update(tea.MouseMsg{Button: tea.MouseButtonNone, Action: tea.MouseActionRelease, X: targetX + 13, Y: targetY})
	if copiedText != "Copyable World" {
		t.Fatalf("expected dragged text %q copied to clipboard, got %q", "Copyable World", copiedText)
	}
	if !strings.Contains(ansi.Strip(m.View()), "✓ Copied 14 chars") {
		t.Fatalf("expected copy toast in editor right hint, got:\n%s", ansi.Strip(m.View()))
	}

	// 2. /copy 复制最近一条助手回复
	copiedText = ""
	m.inputArea.SetValue("/copy")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if copiedText != "Hello Copyable World 你好世界" {
		t.Fatalf("expected /copy to copy latest reply, got %q", copiedText)
	}

	// 3. /mouse off 切换为终端原生选择模式并产生 DisableMouse 命令
	m.inputArea.SetValue("/mouse off")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mouseEnabled {
		t.Fatalf("expected mouseEnabled=false after '/mouse off'")
	}
	if m.pendingCmd == nil {
		t.Fatalf("expected pending tea.DisableMouse cmd after '/mouse off'")
	}
}

func TestTUI_AskUser_SingleMultiSelectSubmitDoesNotPanic(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	respCh := make(chan AskUserResult, 1)
	_, _ = m.Update(AskUserQuestionMsg{
		Questions: []AskUserQuestion{
			{
				Header:      "Scope",
				Question:    "Select items",
				MultiSelect: true,
				Options: []AskUserOption{
					{Label: "Alpha"},
					{Label: "Beta"},
				},
			},
		},
		ResponseCh: respCh,
	})

	// 选中 Alpha -> 向下移到 Submit 行（2 options + 1 Type something = idx 3）-> Enter 提交
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// 渲染视图不应 panic
	_ = m.View()

	select {
	case res := <-respCh:
		if res.Cancelled || len(res.Answers) != 1 || len(res.Answers[0].Selected) != 1 || res.Answers[0].Selected[0] != "Alpha" {
			t.Fatalf("unexpected AskUserResult: %+v", res)
		}
	default:
		t.Fatalf("expected AskUserResult submitted on single multi-select question")
	}
}

func TestTUI_SubagentDataFlowAndTabs(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	_, _ = m.Update(TurnStartMsg{AgentID: PrimaryAgentID, Turn: 0})
	_, _ = m.Update(ToolCallStartMsg{
		AgentID:  PrimaryAgentID,
		CallID:   "call_sub_1",
		ToolName: "subagent",
		ArgsRaw:  `{"tasks":[{"agent":"pro1","task":"argue for speed"},{"agent":"con1","task":"argue for craft"}]}`,
	})
	_, _ = m.Update(AgentFlowMsg{
		ParentID:  PrimaryAgentID,
		ChildID:   "sub_pro1_1",
		Role:      "pro1",
		Direction: "dispatch",
		Payload:   "argue for speed",
	})
	_, _ = m.Update(AgentStreamDeltaMsg{AgentID: "sub_pro1_1", DeltaText: "Speed wins!"})
	_, _ = m.Update(AgentFlowMsg{
		ParentID:  PrimaryAgentID,
		ChildID:   "sub_pro1_1",
		Role:      "pro1",
		Direction: "return",
		Payload:   "Speed wins!",
		Duration:  400 * time.Millisecond,
	})

	view := m.View()
	if !strings.Contains(view, PrimaryAgentID+" ──▶") || !strings.Contains(view, "pro1") || !strings.Contains(view, "Speed wins!") {
		t.Fatalf("expected subagent data flow in main view, got:\n%s", view)
	}
	if !strings.Contains(view, "2:pro1") {
		t.Fatalf("expected subagent tab 2:pro1 in tab bar, got:\n%s", view)
	}
}

func TestTUI_LoginLogoutAndModelSelector(t *testing.T) {
	tmp := t.TempDir()
	store := auth.NewStoreWithPath(filepath.Join(tmp, "auth.json"))
	m := createTestMainUIModel(t, nil)
	m.SetAuthStore(store)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	// 1. /login qoder -> prompts for key -> Enter saves to auth.db
	m.inputArea.SetValue("/login qoder")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay.Kind != OverlayLoginKey || m.overlay.TargetProv != "qoder" {
		t.Fatalf("expected OverlayLoginKey for qoder, got %+v", m.overlay)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pt-secret-key")})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if k, _, _, ok := store.ResolveCredential("qoder"); !ok || k != "pt-secret-key" {
		t.Fatalf("expected qoder key saved in auth.db, got (%q, %v)", k, ok)
	}

	// 2. /models -> opens Model Selector showing authenticated qoder models
	var switchedTo auth.ModelEntry
	var persisted bool
	m.SetModelChangeHandler(func(entry auth.ModelEntry, persist bool) error {
		switchedTo = entry
		persisted = persist
		return nil
	})
	m.inputArea.SetValue("/models")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay.Kind != OverlayModelSelect {
		t.Fatalf("expected OverlayModelSelect, got %v", m.overlay.Kind)
	}
	ovView := m.View()
	if !strings.Contains(ovView, "Select Model") || !strings.Contains(ovView, "qoder/auto") {
		t.Fatalf("expected Select Model overlay with qoder/auto, got:\n%s", ovView)
	}
	// Ctrl+S saves as default model
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if switchedTo.FullName != "qoder/auto" || m.header.ModelName != "auto" || !persisted {
		t.Fatalf("expected model saved as default qoder/auto, got %+v / %q / persisted=%v", switchedTo, m.header.ModelName, persisted)
	}

	// 3. /logout qoder -> removes credential
	m.inputArea.SetValue("/logout qoder")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if _, _, _, ok := store.ResolveCredential("qoder"); ok {
		t.Fatalf("expected qoder credential removed after /logout")
	}
}

func TestTUI_SlashCommandCompletion(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	// Typing "/" shows completion menu
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	view := m.View()
	if !strings.Contains(view, "/models") || !strings.Contains(view, "/skills") || !strings.Contains(view, "/mcp") {
		t.Fatalf("expected slash command completion menu in view, got:\n%s", view)
	}

	// Typing "lo" filters to /login and /logout
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("lo")})
	view2 := m.View()
	if !strings.Contains(view2, "/login") || !strings.Contains(view2, "/logout") || strings.Contains(view2, "/zentui") {
		t.Fatalf("expected filtered slash commands (/login, /logout), got:\n%s", view2)
	}

	// Down selects /logout, Tab completes "/logout "
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := m.InputArea().Value(); got != "/logout " {
		t.Fatalf("expected Tab to complete '/logout ', got %q", got)
	}
}

func TestTUI_AskUserQuestionDialog(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 110, Height: 40})

	respCh := make(chan AskUserResult, 1)
	_, _ = m.Update(AskUserQuestionMsg{
		ResponseCh: respCh,
		Questions: []AskUserQuestion{
			{
				Question: "Which auth method?",
				Header:   "Auth",
				Options: []AskUserOption{
					{Label: "JWT", Description: "Stateless token", Preview: "Authorization: Bearer ..."},
					{Label: "Session", Description: "Cookie store"},
				},
			},
			{
				Question:    "Which extras?",
				Header:      "Extras",
				MultiSelect: true,
				Options: []AskUserOption{
					{Label: "Metrics", Description: "Prometheus"},
					{Label: "Tracing", Description: "OpenTelemetry"},
				},
			},
		},
	})

	view := m.View()
	if !strings.Contains(view, "ask_user_question") || !strings.Contains(view, "Which auth method?") || !strings.Contains(view, "preview") {
		t.Fatalf("expected ask_user_question dialog with preview in view, got:\n%s", view)
	}

	// Pick option 1 ("JWT") -> advances to tab 1 ("Extras")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	// Check option 0 ("Metrics") in multi-select, then navigate to Next and press Enter -> Submit tab
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	// Submit tab: Enter submits
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	res := <-respCh
	if res.Cancelled || len(res.Answers) != 2 {
		t.Fatalf("expected 2 non-cancelled answers, got %+v", res)
	}
	if res.Answers[0].Answer != "JWT" || len(res.Answers[1].Selected) != 1 || res.Answers[1].Selected[0] != "Metrics" {
		t.Fatalf("unexpected answers: %+v", res.Answers)
	}
}

func TestTUI_ResumeCommandAndOverlay(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	var resumedID string
	m.SetSessionHandlers(
		func() ([]storage.SessionSummary, error) {
			return []storage.SessionSummary{
				{SessionID: "sess_1001", MessageCount: 4, FirstPrompt: "build http cache", UpdatedAt: time.Now()},
				{SessionID: "sess_1002", MessageCount: 2, FirstPrompt: "fix login bug", UpdatedAt: time.Now().Add(-time.Hour)},
			}, nil
		},
		func(sessionID string) ([]ai.Message, error) {
			resumedID = sessionID
			return []ai.Message{
				ai.NewUserMessage("build http cache"),
				ai.NewAssistantMessage("Here is the cache middleware plan.", ""),
			}, nil
		},
	)

	m.inputArea.SetValue("/resume")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay.Kind != OverlayResumeSelect {
		t.Fatalf("expected OverlayResumeSelect, got %v", m.overlay.Kind)
	}
	view := m.View()
	if !strings.Contains(view, "Resume Conversation") || !strings.Contains(view, "sess_1001") || !strings.Contains(view, "build http cache") {
		t.Fatalf("expected Resume Conversation overlay with sess_1001, got:\n%s", view)
	}

	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if resumedID != "sess_1001" || m.header.SessionID != "sess_1001" {
		t.Fatalf("expected resumed sess_1001, got %q / %q", resumedID, m.header.SessionID)
	}
	resumedView := m.View()
	if !strings.Contains(resumedView, "build http cache") || !strings.Contains(resumedView, "Here is the cache middleware plan.") {
		t.Fatalf("expected restored conversation rendered in transcript, got:\n%s", resumedView)
	}
}

func TestTUI_ResetSubagentViewsOnNextPrompt(t *testing.T) {
	var submitted []string
	m := createTestMainUIModel(t, func(prompt string) {
		submitted = append(submitted, prompt)
	})
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	// Simulate previous turn with subagent tab, DAG tree, and active DAG view
	_, _ = m.Update(AgentFlowMsg{
		ParentID:  PrimaryAgentID,
		ChildID:   "sub_impl_1",
		Role:      "implementer",
		Direction: "dispatch",
		Payload:   "scan repo",
	})
	_, _ = m.Update(AgentFlowMsg{
		ParentID:  PrimaryAgentID,
		ChildID:   "sub_impl_1",
		Role:      "implementer",
		Direction: "return",
		Payload:   "done",
	})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})

	if len(m.tabIDs) != 2 || m.activeTabID != "sub_impl_1" || !m.showDAG || len(m.workflowTree.nodes) == 0 {
		t.Fatalf("precondition failed: tabs=%v active=%s showDAG=%v nodes=%d", m.tabIDs, m.activeTabID, m.showDAG, len(m.workflowTree.nodes))
	}

	// Next conversation turn starts via Enter
	m.inputArea.SetValue("next question")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if len(submitted) != 1 || submitted[0] != "next question" {
		t.Fatalf("expected prompt submitted, got %v", submitted)
	}
	if m.activeTabID != PrimaryAgentID {
		t.Fatalf("expected activeTabID reset to %s, got %s", PrimaryAgentID, m.activeTabID)
	}
	if len(m.tabIDs) != 1 || m.tabIDs[0] != PrimaryAgentID {
		t.Fatalf("expected tabIDs reset to [%s], got %v", PrimaryAgentID, m.tabIDs)
	}
	if _, exists := m.agentBuffers["sub_impl_1"]; exists {
		t.Fatalf("expected subagent buffer sub_impl_1 to be removed")
	}
	if m.showDAG {
		t.Fatalf("expected showDAG reset to false")
	}
	if len(m.workflowTree.nodes) != 0 || len(m.tray.order) != 0 {
		t.Fatalf("expected workflowTree and tray reset, got nodes=%d tray=%d", len(m.workflowTree.nodes), len(m.tray.order))
	}
	view := m.View()
	if strings.Contains(view, "2:implementer") || strings.Contains(view, "Tab switch") {
		t.Fatalf("expected subagent tab bar cleared in View, got:\n%s", view)
	}
}

func TestTUI_PerModelThinkingSelectionAndFilterSync(t *testing.T) {
	m := createTestMainUIModel(t, nil)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})

	perModel := map[string]string{
		"qoder/qmodel_38max": "xhigh",
		"qoder/dmodel":       "high",
	}
	m.SetModelThinkingHandlers(
		func(p, model string) string {
			k := strings.ToLower(p + "/" + model)
			if strings.Contains(model, "/") {
				k = strings.ToLower(model)
			}
			if v, ok := perModel[k]; ok {
				return v
			}
			return "off"
		},
		func(p, model, level string) error {
			k := strings.ToLower(p + "/" + model)
			if strings.Contains(model, "/") {
				k = strings.ToLower(model)
			}
			perModel[k] = level
			return nil
		},
	)
	store := auth.NewStoreWithPath(filepath.Join(t.TempDir(), "auth.json"))
	if err := store.Set("qoder", auth.Credential{Type: "api_key", Key: "pt-mock-key"}); err != nil {
		t.Fatalf("store.Set failed: %v", err)
	}
	m.SetAuthStore(store)

	// 打开 /model 弹层
	m.inputArea.SetValue("/model")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	// 输入 dmodel 过滤后，思考选项应立即同步为 dmodel 的 off / high / max（无 medium/xhigh）
	for _, r := range "dmodel" {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	viewFiltered := ansi.Strip(m.View())
	if !strings.Contains(viewFiltered, "[high]") || strings.Contains(viewFiltered, "xhigh") || strings.Contains(viewFiltered, "medium") {
		t.Fatalf("expected filtered dmodel thinking options (off/high/max with [high] active), got:\n%s", viewFiltered)
	}

	// 按 Tab 切换 dmodel 思考档位到 max，再按 Enter 选中 dmodel
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if perModel["qoder/dmodel"] != "max" {
		t.Fatalf("expected dmodel thinking level saved as max, got %q", perModel["qoder/dmodel"])
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.header.ThinkingLevel != "max" || m.header.ModelName != "dmodel" {
		t.Fatalf("expected header synced to dmodel with thinking=max, got model=%q think=%q", m.header.ModelName, m.header.ThinkingLevel)
	}
}
