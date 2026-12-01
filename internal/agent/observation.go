package agent

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"gp/internal/ai"
	"gp/internal/core/compaction"
	"gp/internal/core/retrieval"
	"gp/internal/tools"
)

const (
	DefaultObservationMaskWindow = 5
	DefaultObservationMaskEpoch  = 16
	DefaultHeavyTokens           = 2400
	DefaultHeavyDigestTokens     = retrieval.DefaultHeavyDigestTokens
	DefaultMinEpochSavings       = 2048
	DefaultPressureGamma         = 3.0

	defaultObservationMaskWindow = DefaultObservationMaskWindow
	defaultObservationMaskEpoch  = DefaultObservationMaskEpoch
	minMaskBytes                 = 400
	minMaskLines                 = 8
	minAllowedHeavyTokens        = 1200
	defaultRestoreMaxLines       = 200
	heavyDigestHeaderPrefix      = "[重尾工具输出结构化摘要:"
)

// SetObservationMaskWindow configures how many recent tool-calling turns retain
// their full RoleTool outputs. Values <= 0 disable observation masking.
func (a *AgentInstance) SetObservationMaskWindow(turns int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.observationMaskWindow = turns
}

// GetObservationMaskWindow returns the active observation masking window size in turns.
func (a *AgentInstance) GetObservationMaskWindow() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.observationMaskWindow
}

// SetObservationMaskEpoch configures the discrete Epoch stride for frozen observation masking.
// Default is 16; values <= 0 disable epoch alignment (falling back to window-only masking).
func (a *AgentInstance) SetObservationMaskEpoch(epoch int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.observationMaskEpoch = epoch
}

// GetObservationMaskEpoch returns the active Epoch stride for frozen observation masking.
func (a *AgentInstance) GetObservationMaskEpoch() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.observationMaskEpoch
}

// SetAdaptiveEpochEnabled toggles the E4-Apex adaptive Ski-Rental + Lyapunov epoch gating engine.
func (a *AgentInstance) SetAdaptiveEpochEnabled(enabled bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.adaptiveEpochEnabled = enabled
}

// GetAdaptiveEpochEnabled reports whether the E4-Apex adaptive epoch engine is active.
func (a *AgentInstance) GetAdaptiveEpochEnabled() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.adaptiveEpochEnabled
}

// SetHeavyAdmission configures post-consumption heavy-hitter folding thresholds.
// Positive heavyTokens below 1200 are clamped up to 1200 to avoid write-then-fold cache regressions.
func (a *AgentInstance) SetHeavyAdmission(heavyTokens, digestTokens int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if heavyTokens <= 0 {
		a.heavyTokens = DefaultHeavyTokens
	} else if heavyTokens < minAllowedHeavyTokens {
		a.heavyTokens = minAllowedHeavyTokens
	} else {
		a.heavyTokens = heavyTokens
	}
	if digestTokens <= 0 {
		a.heavyDigestTokens = DefaultHeavyDigestTokens
	} else {
		a.heavyDigestTokens = digestTokens
	}
}

// applyObservationMasking keeps tool outputs from the most recent windowTurns
// tool-calling assistant turns verbatim, and replaces older verbose RoleTool outputs
// with compact reversible DTOC placeholders without mutating SessionTree.
func applyObservationMasking(messages []ai.Message, windowTurns int) []ai.Message {
	if windowTurns <= 0 || len(messages) == 0 {
		return messages
	}

	cutoffIdx := findToolWindowCutoff(messages, windowTurns)
	if cutoffIdx <= 0 {
		return messages
	}

	out, _ := maskToolOutputsBefore(messages, cutoffIdx)
	return out
}

// ApplyEpochObservationMaskingWithStats applies Epoch-frozen masking and returns the masked slice,
// active epochID, freezeBoundary index, and number of folded tool outputs.
func ApplyEpochObservationMaskingWithStats(messages []ai.Message, epochStride, minRecentToolTurns int) (out []ai.Message, epochID int, freezeBoundary int, maskedCount int) {
	out, epochID, freezeBoundary, maskedCount, _ = ApplyEpochObservationMaskingWithOffset(messages, epochStride, minRecentToolTurns, 0)
	return out, epochID, freezeBoundary, maskedCount
}

// ApplyEpochObservationMaskingWithOffset applies Epoch-frozen masking using priorToolTurnOffset
// (count of compacted historical tool-calling turns prior to messages[0]) so Epoch progress remains
// monotonic across compactions and advances strictly by logical tool-calling turns (epochStride tool
// turns per Epoch).
func ApplyEpochObservationMaskingWithOffset(messages []ai.Message, epochStride, minRecentToolTurns, priorToolTurnOffset int) (out []ai.Message, epochID int, freezeBoundary int, maskedCount int, epochPos int) {
	if priorToolTurnOffset < 0 {
		priorToolTurnOffset = 0
	}
	if minRecentToolTurns <= 0 || len(messages) == 0 {
		if epochStride > 1 && priorToolTurnOffset > 0 {
			epochID = priorToolTurnOffset / epochStride
			epochPos = priorToolTurnOffset % epochStride
		}
		return messages, epochID, 0, 0, epochPos
	}
	if epochStride <= 1 {
		cutoff := FindToolWindowCutoff(messages, minRecentToolTurns)
		if cutoff <= 0 {
			return messages, 0, 0, 0, 0
		}
		out, maskedCount = maskToolOutputsBefore(messages, cutoff)
		return out, 0, cutoff, maskedCount, 0
	}

	toolIndices := findToolTurnIndices(messages)
	localToolTurns := len(toolIndices)
	globalTotalTurns := priorToolTurnOffset + localToolTurns

	globalCutoffTurn := globalTotalTurns - minRecentToolTurns
	if globalCutoffTurn < 0 {
		globalCutoffTurn = 0
	}

	if priorToolTurnOffset > 0 || localToolTurns > minRecentToolTurns {
		globalFreezeTurn := (globalCutoffTurn / epochStride) * epochStride
		epochID = globalFreezeTurn / epochStride
		epochPos = globalCutoffTurn - globalFreezeTurn

		localFreezeTurn := globalFreezeTurn - priorToolTurnOffset
		if localFreezeTurn <= 0 {
			return messages, epochID, 0, 0, epochPos
		}
		if localFreezeTurn >= localToolTurns {
			freezeBoundary = len(messages)
		} else {
			freezeBoundary = toolIndices[localFreezeTurn]
		}
		if freezeBoundary <= 0 {
			return messages, epochID, 0, 0, epochPos
		}
		out, maskedCount = maskToolOutputsBefore(messages, freezeBoundary)
		return out, epochID, freezeBoundary, maskedCount, epochPos
	}

	// Fallback safeguard: when a conversation has at most minRecentToolTurns tool calls followed
	// by a long non-tool tail while still holding a maskable oversized tool output, fold prior to
	// the recent message tail once conversation length reaches epochStride + 2*minRecentToolTurns.
	if hasMaskableToolOutput(messages) && len(messages) >= epochStride+minRecentToolTurns*2 {
		if fallback := findTailMessageCutoff(messages, minRecentToolTurns*2); fallback > 0 {
			out, maskedCount = maskToolOutputsBefore(messages, fallback)
			return out, epochID, fallback, maskedCount, epochPos
		}
	}

	return messages, epochID, 0, 0, epochPos
}

func findToolTurnIndices(messages []ai.Message) []int {
	var indices []int
	for i, m := range messages {
		if m.Role == ai.RoleAssistant && len(m.ToolCalls) > 0 {
			indices = append(indices, i)
		}
	}
	return indices
}

func hasMaskableToolOutput(messages []ai.Message) bool {
	for _, m := range messages {
		if m.Role == ai.RoleTool && shouldMaskObservation(m.Content) {
			return true
		}
	}
	return false
}

func findTailMessageCutoff(messages []ai.Message, keepTail int) int {
	if len(messages) <= keepTail || keepTail <= 0 {
		return -1
	}
	idx := len(messages) - keepTail
	// Avoid splitting right after an assistant tool_call before its tool_result.
	for idx > 0 && messages[idx].Role == ai.RoleTool {
		idx--
	}
	return idx
}

// FindToolWindowCutoff locates the start index of the most recent windowTurns tool-calling turns.
func FindToolWindowCutoff(messages []ai.Message, windowTurns int) int {
	return findToolWindowCutoff(messages, windowTurns)
}

func findToolWindowCutoff(messages []ai.Message, windowTurns int) int {
	toolTurns := 0
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == ai.RoleAssistant && len(messages[i].ToolCalls) > 0 {
			toolTurns++
			if toolTurns == windowTurns {
				return i
			}
		}
	}
	return -1
}

func maskToolOutputsBefore(messages []ai.Message, boundary int) ([]ai.Message, int) {
	callNames := collectToolCallNames(messages)

	out := make([]ai.Message, len(messages))
	copy(out, messages)

	maskedCount := 0
	for i := 0; i < boundary; i++ {
		if out[i].Role != ai.RoleTool {
			continue
		}
		if isMaskedToolPlaceholder(out[i].Content) {
			maskedCount++
			continue
		}
		if !shouldMaskObservation(out[i].Content) {
			continue
		}
		out[i].Content = formatMaskedToolPlaceholder(callNames[out[i].ToolCallID], out[i].ToolCallID, out[i].Content)
		maskedCount++
	}
	return out, maskedCount
}

func collectToolCallNames(messages []ai.Message) map[string]string {
	callNames := make(map[string]string)
	for _, m := range messages {
		if m.Role != ai.RoleAssistant {
			continue
		}
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				callNames[tc.ID] = tc.Function.Name
			}
		}
	}
	return callNames
}

func isMaskedToolPlaceholder(content string) bool {
	return strings.HasPrefix(content, "[已折叠历史工具输出:") || strings.HasPrefix(content, "[compacted tool output:")
}

func isHeavyDigestContent(content string) bool {
	return strings.HasPrefix(content, heavyDigestHeaderPrefix)
}

func formatMaskedToolPlaceholder(toolName, callID, content string) string {
	if toolName == "" {
		toolName = "unknown"
	}
	lines := countLines(content)
	sizeStr := formatByteSize(len(content))
	return fmt.Sprintf(
		"[已折叠历史工具输出: tool=%s call_id=%s | 原文 %d 行 / %s; 若后续确需查看原文，请调用 restore_observation(call_id=%q)]",
		toolName, callID, lines, sizeStr, callID,
	)
}

// AdaptiveEpochConfig parameterizes E4-Apex monotonic single-breakpoint Epoch gating,
// 2-competitive Ski-Rental rent accumulation, Lyapunov spatial pressure, and heavy-hitter folding.
type AdaptiveEpochConfig struct {
	MinRecentToolTurns   int
	MinEpochSavings      int64
	PressureGamma        float64
	SoftWindowTokens     int64
	HeavyTokens          int
	HeavyDigestTokens    int
	WorkingSetEnabled    bool
	WorkingSetBudget     int
	WorkingSetFloorRatio float64
	HasUserQuery         bool
	BaseOverheadTokens   int64
}

// AdaptiveEpochState stores monotonic Epoch commit coordinates, Ski-Rental holding rent,
// and closed-loop input_tokens calibration state across turns.
type AdaptiveEpochState struct {
	EpochID                 int
	EpochCommitTurn         int
	CumEvictRent            float64
	LastRentEvalTurn        int
	PrevWSTokens            int64
	PrevMsgsTokens          int64
	LastObservedEstTokens   int64
	LastObservedInputTokens int64
	TokenScale              float64
}

func effectiveTokenScale(state AdaptiveEpochState) float64 {
	if state.TokenScale > 1.0 && !math.IsNaN(state.TokenScale) && !math.IsInf(state.TokenScale, 0) {
		return math.Min(2.0, state.TokenScale)
	}
	return 1.0
}

// CalibrateContextTokens aligns local token estimation against observed API input_tokens
// using marginal scaling plus upstream prompt overhead when available.
func CalibrateContextTokens(estTokens int64, state AdaptiveEpochState) int64 {
	if estTokens <= 0 {
		if state.LastObservedInputTokens > 0 {
			return state.LastObservedInputTokens
		}
		return 0
	}
	scale := effectiveTokenScale(state)
	if state.LastObservedInputTokens <= 0 || state.LastObservedEstTokens <= 0 {
		if scale > 1.0 {
			return int64(math.Round(float64(estTokens) * scale))
		}
		return estTokens
	}
	delta := estTokens - state.LastObservedEstTokens
	projected := state.LastObservedInputTokens + int64(math.Round(float64(delta)*scale))
	if projected > estTokens {
		return projected
	}
	return estTokens
}

func isHeavyObservation(content string, heavyTokens int, scale float64) bool {
	est := float64(compaction.EstimateTextTokens(content))
	if scale > 1.0 {
		est *= math.Min(1.8, scale)
	}
	return est > float64(heavyTokens)
}

// ComputeLyapunovPressure returns the deadzoned quadratic Lyapunov drift factor P(rho):
// P(rho) = 1.0 for rho <= 0.70, and grows nonlinearly above 0.70 as rho -> 1.0.
func ComputeLyapunovPressure(rho, gamma float64) float64 {
	if gamma <= 0 {
		gamma = DefaultPressureGamma
	}
	if rho <= 0.70 {
		return 1.0
	}
	excess := math.Min(1.0, (rho-0.70)/0.30)
	return 1.0 + gamma*(excess*excess)/(1.0-0.75*excess*excess)
}

// ShouldCommitAdaptiveEpoch evaluates whether advancing the monotonic Epoch commit boundary
// satisfies the hard negative-ROI guard and 2-competitive Ski-Rental stopping rule under P(rho).
func ShouldCommitAdaptiveEpoch(
	deltaEvict int64,
	lInv int64,
	curCtxTokens int64,
	epochCommitTurn int,
	cumRent float64,
	cfg AdaptiveEpochConfig,
) (commit bool, netSaved int64) {
	if deltaEvict <= 0 {
		return false, 0
	}

	floorRatio := cfg.WorkingSetFloorRatio
	if floorRatio <= 0 || floorRatio > 1.0 {
		floorRatio = 0.65
	}
	wsGrowth := int64(0)
	if cfg.WorkingSetEnabled && cfg.HasUserQuery && epochCommitTurn == 0 {
		wsCap := int64(float64(cfg.WorkingSetBudget) * floorRatio)
		if wsCap <= 0 {
			wsCap = int64(cfg.WorkingSetBudget)
		}
		wsGrowth = deltaEvict
		if wsCap > 0 && wsCap < wsGrowth {
			wsGrowth = wsCap
		}
	}
	netSaved = deltaEvict - wsGrowth
	if netSaved <= 0 {
		return false, netSaved
	}

	softLimit := cfg.SoftWindowTokens
	if softLimit <= 0 {
		softLimit = int64(float64(compaction.DefaultContextWindow) * 0.80)
	}
	rho := float64(curCtxTokens) / float64(softLimit)
	pressureBoost := ComputeLyapunovPressure(rho, cfg.PressureGamma)

	minSavings := cfg.MinEpochSavings
	if minSavings <= 0 {
		minSavings = DefaultMinEpochSavings
	}
	if rho > 0.80 {
		relief := math.Max(0.25, 1.0-0.75*(rho-0.80)/0.40)
		minSavings = int64(float64(minSavings) * relief)
	}
	if capMin := softLimit / 4; capMin > 0 && minSavings > capMin {
		minSavings = capMin
	}
	if netSaved < minSavings {
		return false, netSaved
	}

	// Hard negative-ROI guard: never break cache when netSaved < 0.12 * L_inv unless critical pressure (rho >= 0.95).
	if lInv > 0 && float64(netSaved) < 0.12*float64(lInv) && rho < 0.95 {
		return false, netSaved
	}

	rebuildCost := math.Max(0.0, 1.15*float64(lInv)-1.25*float64(netSaved))
	return cumRent >= rebuildCost/pressureBoost, netSaved
}

func resolveHeavyThresholds(cfg AdaptiveEpochConfig) (heavyTokens, digestTokens int) {
	heavyTokens = cfg.HeavyTokens
	if heavyTokens <= 0 {
		heavyTokens = DefaultHeavyTokens
	} else if heavyTokens < minAllowedHeavyTokens {
		heavyTokens = minAllowedHeavyTokens
	}
	digestTokens = cfg.HeavyDigestTokens
	if digestTokens <= 0 {
		digestTokens = DefaultHeavyDigestTokens
	}
	return heavyTokens, digestTokens
}

func turnToLocalBoundary(commitTurn, priorToolTurnOffset int, toolIndices []int, msgCount int) int {
	localCommit := commitTurn - priorToolTurnOffset
	if localCommit <= 0 {
		return 0
	}
	if localCommit >= len(toolIndices) {
		return msgCount
	}
	return toolIndices[localCommit]
}

func computeHasAssistantAfter(messages []ai.Message) []bool {
	hasAsst := make([]bool, len(messages))
	seenAsst := false
	for i := len(messages) - 1; i >= 0; i-- {
		hasAsst[i] = seenAsst
		if messages[i].Role == ai.RoleAssistant {
			seenAsst = true
		}
	}
	return hasAsst
}

// ApplyAdaptiveEpochObservationMasking applies E4-Apex monotonic single-breakpoint Epoch masking,
// 2-competitive Ski-Rental + Lyapunov gating, and post-consumption heavy-hitter structural folding.
func ApplyAdaptiveEpochObservationMasking(
	messages []ai.Message,
	priorToolTurnOffset int,
	state AdaptiveEpochState,
	cfg AdaptiveEpochConfig,
) (out []ai.Message, nextState AdaptiveEpochState, freezeBoundary int, maskedCount int, switched bool) {
	if priorToolTurnOffset < 0 {
		priorToolTurnOffset = 0
	}
	nextState = state
	if nextState.EpochCommitTurn < 0 {
		nextState.EpochCommitTurn = 0
	}
	if cfg.MinRecentToolTurns <= 0 || len(messages) == 0 {
		return messages, nextState, 0, 0, false
	}

	toolIndices := findToolTurnIndices(messages)
	localToolTurns := len(toolIndices)
	globalTotalTurns := priorToolTurnOffset + localToolTurns

	heavyTokens, digestTokens := resolveHeavyThresholds(cfg)
	callNames := collectToolCallNames(messages)
	hasAsstAfter := computeHasAssistantAfter(messages)

	curBoundary := turnToLocalBoundary(nextState.EpochCommitTurn, priorToolTurnOffset, toolIndices, len(messages))
	candCommitTurn := globalTotalTurns - cfg.MinRecentToolTurns
	if candCommitTurn < 0 {
		candCommitTurn = 0
	}
	candBoundary := turnToLocalBoundary(candCommitTurn, priorToolTurnOffset, toolIndices, len(messages))

	// Compute heavy-hitter digests (post-consumption) and effective token sizes from curBoundary onward.
	heavyDigests := make(map[int]string)
	effTokens := make([]int64, len(messages))
	var curRecentToks int64
	var deltaEvict int64

	for i := 0; i < curBoundary; i++ {
		if messages[i].Role == ai.RoleTool && !isMaskedToolPlaceholder(messages[i].Content) && shouldMaskObservation(messages[i].Content) {
			ph := formatMaskedToolPlaceholder(callNames[messages[i].ToolCallID], messages[i].ToolCallID, messages[i].Content)
			effTokens[i] = compaction.EstimateTextTokens(ph)
		} else {
			effTokens[i] = compaction.EstimateMessageTokens(messages[i])
		}
		curRecentToks += effTokens[i]
	}

	heavyScale := effectiveTokenScale(nextState)
	for i := curBoundary; i < len(messages); i++ {
		m := messages[i]
		if m.Role == ai.RoleTool && hasAsstAfter[i] && !isMaskedToolPlaceholder(m.Content) && !isHeavyDigestContent(m.Content) {
			if isHeavyObservation(m.Content, heavyTokens, heavyScale) {
				digest := CondenseStructuralObservation(callNames[m.ToolCallID], m.ToolCallID, m.Content, digestTokens)
				heavyDigests[i] = digest
				effTokens[i] = compaction.EstimateTextTokens(digest) + 4
			} else {
				effTokens[i] = compaction.EstimateMessageTokens(m)
			}
		} else {
			effTokens[i] = compaction.EstimateMessageTokens(m)
		}
		curRecentToks += effTokens[i]

		if i < candBoundary && m.Role == ai.RoleTool && !isMaskedToolPlaceholder(m.Content) && shouldMaskObservation(m.Content) {
			ph := formatMaskedToolPlaceholder(callNames[m.ToolCallID], m.ToolCallID, m.Content)
			phTok := compaction.EstimateTextTokens(ph) + 4
			if effTokens[i] > phTok {
				deltaEvict += effTokens[i] - phTok
			}
		}
	}

	freezeBoundary = curBoundary
	if candCommitTurn > nextState.EpochCommitTurn && candBoundary > curBoundary {
		if globalTotalTurns > nextState.LastRentEvalTurn {
			nextState.LastRentEvalTurn = globalTotalTurns
			if deltaEvict > 0 {
				nextState.CumEvictRent += 0.10 * float64(deltaEvict)
			}
		}
		lInv := nextState.PrevWSTokens + nextState.PrevMsgsTokens
		if nextState.PrevMsgsTokens <= 0 {
			lInv = nextState.PrevWSTokens + curRecentToks
		}
		curCtxTokens := CalibrateContextTokens(cfg.BaseOverheadTokens+nextState.PrevWSTokens+curRecentToks, nextState)
		if commit, _ := ShouldCommitAdaptiveEpoch(deltaEvict, lInv, curCtxTokens, nextState.EpochCommitTurn, nextState.CumEvictRent, cfg); commit {
			nextState.EpochCommitTurn = candCommitTurn
			nextState.EpochID++
			nextState.CumEvictRent = 0
			freezeBoundary = candBoundary
			switched = true
		}
	}

	out, maskedCount = maskToolOutputsBefore(messages, freezeBoundary)
	for idx, digest := range heavyDigests {
		if idx >= freezeBoundary && digest != "" {
			out[idx].Content = digest
		}
	}
	return out, nextState, freezeBoundary, maskedCount, switched
}

// PreviewAdaptiveEpochMasking renders a read-only masked view at the current committed Epoch boundary
// plus heavy-hitter folding without mutating Ski-Rental rent state.
func PreviewAdaptiveEpochMasking(
	messages []ai.Message,
	priorToolTurnOffset int,
	state AdaptiveEpochState,
	cfg AdaptiveEpochConfig,
) []ai.Message {
	if len(messages) == 0 || cfg.MinRecentToolTurns <= 0 {
		return messages
	}
	if priorToolTurnOffset < 0 {
		priorToolTurnOffset = 0
	}
	toolIndices := findToolTurnIndices(messages)
	boundary := turnToLocalBoundary(state.EpochCommitTurn, priorToolTurnOffset, toolIndices, len(messages))
	out, _ := maskToolOutputsBefore(messages, boundary)

	heavyTokens, digestTokens := resolveHeavyThresholds(cfg)
	heavyScale := effectiveTokenScale(state)
	callNames := collectToolCallNames(messages)
	hasAsstAfter := computeHasAssistantAfter(messages)
	for i := boundary; i < len(out); i++ {
		m := out[i]
		if m.Role == ai.RoleTool && hasAsstAfter[i] && !isMaskedToolPlaceholder(m.Content) && !isHeavyDigestContent(m.Content) {
			if isHeavyObservation(m.Content, heavyTokens, heavyScale) {
				out[i].Content = CondenseStructuralObservation(callNames[m.ToolCallID], m.ToolCallID, m.Content, digestTokens)
			}
		}
	}
	return out
}

// CondenseStructuralObservation folds an oversized post-consumption tool output into a structure-preserving
// head + structural anchors + tail digest capped around maxTokens, keeping a restore_observation handle.
func CondenseStructuralObservation(toolName, callID, content string, maxTokens int) string {
	if maxTokens <= 0 {
		maxTokens = DefaultHeavyDigestTokens
	}
	if toolName == "" {
		toolName = "unknown"
	}
	lines := strings.Split(content, "\n")
	origTokens := compaction.EstimateTextTokens(content)
	header := fmt.Sprintf(
		"%s tool=%s call_id=%s | 原文 %d 行 / %s (约 %d tokens); 如需查看原文细节，请调用 restore_observation(call_id=%q)]",
		heavyDigestHeaderPrefix, toolName, callID, len(lines), formatByteSize(len(content)), origTokens, callID,
	)
	if len(lines) <= 12 {
		return header + "\n" + content
	}

	bodyBudget := maxTokens - int(compaction.EstimateTextTokens(header)) - 8
	if bodyBudget < 120 {
		bodyBudget = maxTokens
	}

	type linePick struct {
		idx int
		txt string
	}
	picked := make(map[int]bool)
	usedToks := 0
	var picks []linePick

	addLine := func(idx int) bool {
		if idx < 0 || idx >= len(lines) || picked[idx] {
			return true
		}
		ln := lines[idx]
		if len(ln) > 360 {
			ln = retrieval.TruncateUTF8Bytes(ln, 360) + "..."
		}
		tk := int(compaction.EstimateTextTokens(ln)) + 1
		if usedToks+tk > bodyBudget && len(picks) > 0 {
			return false
		}
		picked[idx] = true
		picks = append(picks, linePick{idx: idx, txt: ln})
		usedToks += tk
		return true
	}

	headCap := bodyBudget * 35 / 100
	for i := 0; i < len(lines) && usedToks < headCap; i++ {
		if !addLine(i) {
			break
		}
	}
	tailCap := usedToks + bodyBudget*25/100
	for i := len(lines) - 1; i >= 0 && usedToks < tailCap; i-- {
		if !addLine(i) {
			break
		}
	}
	for i := 0; i < len(lines) && usedToks < bodyBudget; i++ {
		if picked[i] {
			continue
		}
		if retrieval.IsStructuralAnchorLine(strings.TrimSpace(lines[i])) {
			if !addLine(i) {
				break
			}
		}
	}

	sort.Slice(picks, func(i, j int) bool { return picks[i].idx < picks[j].idx })

	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	prev := -1
	for _, p := range picks {
		if prev >= 0 && p.idx > prev+1 {
			fmt.Fprintf(&b, "... [%d lines omitted; call_id=%s] ...\n", p.idx-prev-1, callID)
		}
		b.WriteString(p.txt)
		b.WriteByte('\n')
		prev = p.idx
	}
	if prev >= 0 && prev < len(lines)-1 {
		fmt.Fprintf(&b, "... [%d trailing lines omitted; call_id=%s] ...", len(lines)-1-prev, callID)
	}
	return strings.TrimSpace(b.String())
}

func shouldMaskObservation(content string) bool {
	if len(content) <= minMaskBytes && countLines(content) <= minMaskLines {
		return false
	}
	return true
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func formatByteSize(b int) string {
	if b < 1024 {
		return fmt.Sprintf("%d B", b)
	}
	return fmt.Sprintf("%.1f KB", float64(b)/1024.0)
}

// restoreObservationTool implements DTOC on-demand restoration of masked historical
// tool outputs directly from the AgentInstance's SessionTree.
type restoreObservationTool struct {
	agent *AgentInstance
}

func (t *restoreObservationTool) Name() string { return "restore_observation" }

func (t *restoreObservationTool) Description() string {
	return "按 call_id 从会话历史中按需还原被折叠的早期工具输出原文（支持 start_line/end_line 分页，单次最多返回 200 行）。当无法通过重读磁盘文件复现历史输出（如历史诊断、远端接口响应或一次性日志）时优先使用本工具。"
}

func (t *restoreObservationTool) InputSchema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"call_id": {"type": "string", "description": "被折叠占位符中的 call_id"},
			"start_line": {"type": "integer", "description": "起始行号（1-based，默认 1）"},
			"end_line": {"type": "integer", "description": "结束行号（1-based，默认 start_line+199）"}
		},
		"required": ["call_id"]
	}`)
}

func (t *restoreObservationTool) ReplayMode() tools.ReplayMode {
	return tools.ReplaySafe
}

func (t *restoreObservationTool) Execute(_ *tools.ToolContext, rawArgs json.RawMessage) (*tools.ToolResult, error) {
	var args struct {
		CallID    string `json:"call_id"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return &tools.ToolResult{Content: fmt.Sprintf("参数解析失败: %v", err), IsError: true}, nil
	}
	callID := strings.TrimSpace(args.CallID)
	if callID == "" {
		return &tools.ToolResult{Content: "缺少必填参数 call_id", IsError: true}, nil
	}

	t.agent.mu.RLock()
	st := t.agent.sessionTree
	t.agent.mu.RUnlock()
	if st == nil {
		return &tools.ToolResult{Content: "当前会话未启用 SessionTree，无法还原历史输出", IsError: true}, nil
	}

	var found string
	var ok bool
	entries := st.GetBranchEntries()
	for i := len(entries) - 1; i >= 0; i-- {
		m := entries[i].Message
		if m.Role == ai.RoleTool && m.ToolCallID == callID {
			found = m.Content
			ok = true
			break
		}
	}
	if !ok {
		return &tools.ToolResult{
			Content: fmt.Sprintf("未在当前会话历史中找到 call_id=%q 的工具输出", callID),
			IsError: true,
		}, nil
	}

	allLines := strings.Split(found, "\n")
	total := len(allLines)
	start := args.StartLine
	if start < 1 {
		start = 1
	}
	if start > total {
		return &tools.ToolResult{
			Content: fmt.Sprintf("[call_id=%s | 共 %d 行，请求的 start_line=%d 超出范围]", callID, total, start),
		}, nil
	}
	end := args.EndLine
	if end < start {
		end = start + defaultRestoreMaxLines - 1
	}
	if end-start+1 > defaultRestoreMaxLines {
		end = start + defaultRestoreMaxLines - 1
	}
	if end > total {
		end = total
	}

	slice := strings.Join(allLines[start-1:end], "\n")
	header := fmt.Sprintf("[call_id=%s | 第 %d-%d 行，共 %d 行]", callID, start, end, total)
	if end < total {
		header += fmt.Sprintf("（后续还有 %d 行，可传 start_line=%d 继续查看）", total-end, end+1)
	}
	return &tools.ToolResult{Content: header + "\n" + slice}, nil
}
