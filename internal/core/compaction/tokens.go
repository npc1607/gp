package compaction

import (
	"unicode/utf8"

	"gp/internal/ai"
)

// DefaultContextWindow 未匹配到已知模型或插件目录时的默认上下文窗口大小 (128k)
const DefaultContextWindow int64 = ai.DefaultContextWindow

// ResolveContextWindow 根据模型标识解析真实的上下文窗口上限（委托 ai 插件与动态目录，不再硬编码厂商私有模型）。
func ResolveContextWindow(modelName string) int64 {
	return ai.ResolveContextWindow(nil, "", modelName)
}

// EstimateTextTokens 使用代码/符号感知的中英文混合启发式估算文本 Token 数。
// 英文单词约 4 字符/token，空白约 6 字符/token，ASCII 标点/代码符号约 1.33 字符/token (3/4)，非 ASCII（如中文）约 1.5 字符/token。
func EstimateTextTokens(s string) int64 {
	if s == "" {
		return 0
	}
	var asciiWord, asciiSpace, asciiSym, nonASCIICount int64
	for _, r := range s {
		if r >= utf8.RuneSelf {
			nonASCIICount++
			continue
		}
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			asciiWord++
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			asciiSpace++
		default:
			asciiSym++
		}
	}
	tokens := (asciiWord+3)/4 + (asciiSpace+5)/6 + (asciiSym*3+3)/4 + (nonASCIICount*2+2)/3
	if tokens < 1 {
		return 1
	}
	return tokens
}

// EstimateMessageTokens 估算单条消息（含正文、Thinking、ToolCalls）占用的 Token 数
func EstimateMessageTokens(msg ai.Message) int64 {
	const perMessageOverhead int64 = 6
	total := perMessageOverhead
	total += EstimateTextTokens(msg.Content)
	total += EstimateTextTokens(msg.Thinking)
	for _, tc := range msg.ToolCalls {
		total += EstimateTextTokens(tc.Function.Name)
		total += EstimateTextTokens(string(tc.Function.Arguments))
		total += 4
	}
	total += int64(len(msg.Images)) * 1000
	return total
}

// EstimateMessagesTokens 估算消息切片的总 Token 占用
func EstimateMessagesTokens(msgs []ai.Message) int64 {
	var total int64
	for _, m := range msgs {
		total += EstimateMessageTokens(m)
	}
	return total
}
