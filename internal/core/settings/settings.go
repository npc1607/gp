package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultModel          = "antigravity/gemini-4-argon"
	DefaultBaseURL        = "https://api.openai.com/v1"
	DefaultThinkingLevel  = "off"
	DefaultMaxConcurrency = 10
	DefaultTokensPerMin   = 100000
)

// Settings 包含了 gp harness 的完整运行时与调度配置
type Settings struct {
	Model                     string            `json:"model,omitempty"`
	BaseURL                   string            `json:"base_url,omitempty"`
	APIKey                    string            `json:"api_key,omitempty"`
	ThinkingLevel             string            `json:"thinking_level,omitempty"`
	ThinkingLevels            map[string]string `json:"thinking_levels,omitempty"` // 按 provider/model 维度记忆独立思考档位
	DefaultTools              []string          `json:"default_tools,omitempty"`
	MaxConcurrency            int               `json:"max_concurrency,omitempty"`
	TokensPerMin              int               `json:"tokens_per_min,omitempty"`
	SystemPrompt              string            `json:"system_prompt,omitempty"`
	SkillDirs                 []string          `json:"skill_dirs,omitempty"`
	DisabledSkills            []string          `json:"disabled_skills,omitempty"`
	UnregisteredSkills        []string          `json:"unregistered_skills,omitempty"`
	DisabledMCPs              []string          `json:"disabled_mcps,omitempty"`
	ExtensionMode             string            `json:"extension_mode,omitempty"` // "unified" (default) | "legacy"
	ExtensionDirs             []string          `json:"extension_dirs,omitempty"`
	DisabledExtensions        []string          `json:"disabled_extensions,omitempty"`
	ExtensionAllowDestructive bool              `json:"extension_allow_destructive,omitempty"`
}

// ResolveThinkingLevel 按 provider/model -> model -> 全局 ThinkingLevel 顺序解析配置的目标思考档位
func (s *Settings) ResolveThinkingLevel(provider, model string) string {
	if s == nil {
		return DefaultThinkingLevel
	}
	if len(s.ThinkingLevels) > 0 {
		for _, k := range thinkingLevelLookupKeys(provider, model) {
			if v := strings.TrimSpace(s.ThinkingLevels[k]); v != "" {
				return v
			}
		}
	}
	if strings.TrimSpace(s.ThinkingLevel) != "" {
		return strings.TrimSpace(s.ThinkingLevel)
	}
	return DefaultThinkingLevel
}

// SetThinkingLevel 保存指定 provider/model 的思考档位，并同步更新全局回退 ThinkingLevel
func (s *Settings) SetThinkingLevel(provider, model, level string) {
	if s == nil {
		return
	}
	level = strings.TrimSpace(level)
	s.ThinkingLevel = level
	key := thinkingLevelKey(provider, model)
	if key == "" {
		return
	}
	if s.ThinkingLevels == nil {
		s.ThinkingLevels = make(map[string]string)
	}
	s.ThinkingLevels[key] = level
}

func thinkingLevelKey(provider, model string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	m := strings.TrimSpace(model)
	if m == "" {
		return ""
	}
	if strings.Contains(m, "/") {
		return strings.ToLower(m)
	}
	if p != "" {
		return p + "/" + strings.ToLower(m)
	}
	return strings.ToLower(m)
}

func thinkingLevelLookupKeys(provider, model string) []string {
	var keys []string
	if k := thinkingLevelKey(provider, model); k != "" {
		keys = append(keys, k)
	}
	m := strings.ToLower(strings.TrimSpace(model))
	if _, after, ok := strings.Cut(m, "/"); ok && after != "" {
		keys = append(keys, after)
	} else if m != "" && len(keys) > 0 && keys[0] != m {
		keys = append(keys, m)
	}
	return keys
}

// IsLegacyExtensionMode 返回是否显式回退到旧版全量注入 MCP 模式
func (s *Settings) IsLegacyExtensionMode() bool {
	return s != nil && strings.EqualFold(strings.TrimSpace(s.ExtensionMode), "legacy")
}

// rawSettings 用于辅助 JSON 反序列化时区分 omitted 与 empty，防止未声明字段覆盖前序层叠值
type rawSettings struct {
	Model                     *string            `json:"model"`
	BaseURL                   *string            `json:"base_url"`
	APIKey                    *string            `json:"api_key"`
	ThinkingLevel             *string            `json:"thinking_level"`
	ThinkingLevels            *map[string]string `json:"thinking_levels"`
	DefaultTools              *[]string          `json:"default_tools"`
	MaxConcurrency            *int               `json:"max_concurrency"`
	TokensPerMin              *int               `json:"tokens_per_min"`
	SystemPrompt              *string            `json:"system_prompt"`
	SkillDirs                 *[]string          `json:"skill_dirs"`
	DisabledSkills            *[]string          `json:"disabled_skills"`
	UnregisteredSkills        *[]string          `json:"unregistered_skills"`
	DisabledMCPs              *[]string          `json:"disabled_mcps"`
	ExtensionMode             *string            `json:"extension_mode"`
	ExtensionDirs             *[]string          `json:"extension_dirs"`
	DisabledExtensions        *[]string          `json:"disabled_extensions"`
	ExtensionAllowDestructive *bool              `json:"extension_allow_destructive"`
}

// DefaultSettings 返回包含标准缺省值的配置对象
func DefaultSettings() Settings {
	return Settings{
		Model:          DefaultModel,
		BaseURL:        DefaultBaseURL,
		APIKey:         "",
		ThinkingLevel:  DefaultThinkingLevel,
		DefaultTools:   []string{"read", "write", "edit", "bash", "subagent", "ask_user_question"},
		MaxConcurrency: DefaultMaxConcurrency,
		TokensPerMin:   DefaultTokensPerMin,
	}
}

// Clone 深拷贝 Settings 结构体及其切片/映射字段
func (s Settings) Clone() Settings {
	cloned := s
	if s.ThinkingLevels != nil {
		cloned.ThinkingLevels = make(map[string]string, len(s.ThinkingLevels))
		for k, v := range s.ThinkingLevels {
			cloned.ThinkingLevels[k] = v
		}
	}
	if s.DefaultTools != nil {
		cloned.DefaultTools = make([]string, len(s.DefaultTools))
		copy(cloned.DefaultTools, s.DefaultTools)
	}
	if s.SkillDirs != nil {
		cloned.SkillDirs = append([]string(nil), s.SkillDirs...)
	}
	if s.DisabledSkills != nil {
		cloned.DisabledSkills = append([]string(nil), s.DisabledSkills...)
	}
	if s.UnregisteredSkills != nil {
		cloned.UnregisteredSkills = append([]string(nil), s.UnregisteredSkills...)
	}
	if s.DisabledMCPs != nil {
		cloned.DisabledMCPs = append([]string(nil), s.DisabledMCPs...)
	}
	if s.ExtensionDirs != nil {
		cloned.ExtensionDirs = append([]string(nil), s.ExtensionDirs...)
	}
	if s.DisabledExtensions != nil {
		cloned.DisabledExtensions = append([]string(nil), s.DisabledExtensions...)
	}
	return cloned
}

// Manager 统一配置管理器，负责用户级与项目级层叠合并及持久化
type Manager struct {
	cwd     string
	homeDir string
}

// NewManager 使用当前工作目录及系统用户 Home 目录创建配置管理器
func NewManager(cwd string) *Manager {
	if cwd == "" {
		if dir, err := os.Getwd(); err == nil {
			cwd = dir
		} else {
			cwd = "."
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return &Manager{
		cwd:     cwd,
		homeDir: home,
	}
}

// NewManagerWithPaths 显式注入路径，便于单元测试完全隔离真实环境
func NewManagerWithPaths(cwd, homeDir string) *Manager {
	if cwd == "" {
		cwd = "."
	}
	if homeDir == "" {
		homeDir = "."
	}
	return &Manager{
		cwd:     cwd,
		homeDir: homeDir,
	}
}

// GlobalPath 返回全局用户级配置文件路径 (~/.gp/settings.json)
func (m *Manager) GlobalPath() string {
	return filepath.Join(m.homeDir, ".gp", "settings.json")
}

// ProjectPath 返回项目级配置文件路径 (<cwd>/.gp/settings.json)
func (m *Manager) ProjectPath() string {
	return filepath.Join(m.cwd, ".gp", "settings.json")
}

// Load 按优先级合并加载配置：默认值 -> 全局配置 -> 项目配置 -> 环境变量
func (m *Manager) Load() (*Settings, error) {
	s := DefaultSettings()

	if err := m.loadFromFile(m.GlobalPath(), &s); err != nil {
		return nil, fmt.Errorf("load global settings from %s: %w", m.GlobalPath(), err)
	}

	if err := m.loadFromFile(m.ProjectPath(), &s); err != nil {
		return nil, fmt.Errorf("load project settings from %s: %w", m.ProjectPath(), err)
	}

	m.applyEnvOverrides(&s)
	res := s.Clone()
	return &res, nil
}

func (m *Manager) loadFromFile(path string, target *Settings) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil
	}

	var raw rawSettings
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	if raw.Model != nil {
		target.Model = *raw.Model
	}
	if raw.BaseURL != nil {
		target.BaseURL = *raw.BaseURL
	}
	if raw.APIKey != nil {
		target.APIKey = *raw.APIKey
	}
	if raw.ThinkingLevel != nil {
		target.ThinkingLevel = *raw.ThinkingLevel
	}
	if raw.ThinkingLevels != nil {
		if target.ThinkingLevels == nil {
			target.ThinkingLevels = make(map[string]string, len(*raw.ThinkingLevels))
		}
		for k, v := range *raw.ThinkingLevels {
			key := strings.TrimSpace(k)
			val := strings.TrimSpace(v)
			if key == "" {
				continue
			}
			if val == "" {
				delete(target.ThinkingLevels, key)
			} else {
				target.ThinkingLevels[key] = val
			}
		}
	}
	if raw.DefaultTools != nil {
		tools := make([]string, len(*raw.DefaultTools))
		copy(tools, *raw.DefaultTools)
		target.DefaultTools = tools
	}
	if raw.MaxConcurrency != nil {
		target.MaxConcurrency = *raw.MaxConcurrency
	}
	if raw.TokensPerMin != nil {
		target.TokensPerMin = *raw.TokensPerMin
	}
	if raw.SystemPrompt != nil {
		target.SystemPrompt = *raw.SystemPrompt
	}
	if raw.SkillDirs != nil {
		target.SkillDirs = append([]string(nil), (*raw.SkillDirs)...)
	}
	if raw.DisabledSkills != nil {
		target.DisabledSkills = append([]string(nil), (*raw.DisabledSkills)...)
	}
	if raw.UnregisteredSkills != nil {
		target.UnregisteredSkills = append([]string(nil), (*raw.UnregisteredSkills)...)
	}
	if raw.DisabledMCPs != nil {
		target.DisabledMCPs = append([]string(nil), (*raw.DisabledMCPs)...)
	}
	if raw.ExtensionMode != nil {
		target.ExtensionMode = *raw.ExtensionMode
	}
	if raw.ExtensionDirs != nil {
		target.ExtensionDirs = append([]string(nil), (*raw.ExtensionDirs)...)
	}
	if raw.DisabledExtensions != nil {
		target.DisabledExtensions = append([]string(nil), (*raw.DisabledExtensions)...)
	}
	if raw.ExtensionAllowDestructive != nil {
		target.ExtensionAllowDestructive = *raw.ExtensionAllowDestructive
	}
	return nil
}

func (m *Manager) applyEnvOverrides(target *Settings) {
	if val := os.Getenv("GP_MODEL"); val != "" {
		target.Model = val
	} else if val := os.Getenv("PI_MODEL"); val != "" {
		target.Model = val
	}

	if val := os.Getenv("GP_BASE_URL"); val != "" {
		target.BaseURL = val
	} else if val := os.Getenv("OPENAI_BASE_URL"); val != "" {
		target.BaseURL = val
	}

	if val := os.Getenv("GP_API_KEY"); val != "" {
		target.APIKey = val
	} else if val := os.Getenv("OPENAI_API_KEY"); val != "" {
		target.APIKey = val
	}

	if val := os.Getenv("GP_THINKING_LEVEL"); val != "" {
		target.ThinkingLevel = val
	}

	if val := os.Getenv("GP_SYSTEM_PROMPT"); val != "" {
		target.SystemPrompt = val
	}

	if val := os.Getenv("GP_MAX_CONCURRENCY"); val != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
			target.MaxConcurrency = n
		}
	}

	if val := os.Getenv("GP_TOKENS_PER_MIN"); val != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n > 0 {
			target.TokensPerMin = n
		}
	}

	if val := os.Getenv("GP_TOOLS"); val != "" {
		var tools []string
		for t := range strings.SplitSeq(val, ",") {
			if trimmed := strings.TrimSpace(t); trimmed != "" {
				tools = append(tools, trimmed)
			}
		}
		if len(tools) > 0 {
			target.DefaultTools = tools
		}
	}
}

// SaveToFile 将配置序列化格式化保存至指定文件
func (m *Manager) SaveToFile(path string, s Settings) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal settings: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write settings to %s: %w", path, err)
	}
	return nil
}

// SaveGlobal 保存配置至全局配置文件 (~/.gp/settings.json)
func (m *Manager) SaveGlobal(s Settings) error {
	return m.SaveToFile(m.GlobalPath(), s)
}

// LoadGlobalOnly 仅读取全局配置文件 (~/.gp/settings.json)，不叠加默认值、项目级配置或环境变量
func (m *Manager) LoadGlobalOnly() (*Settings, error) {
	var s Settings
	if err := m.loadFromFile(m.GlobalPath(), &s); err != nil {
		return nil, fmt.Errorf("load global settings from %s: %w", m.GlobalPath(), err)
	}
	res := s.Clone()
	return &res, nil
}

// UpdateGlobal 仅对全局配置文件中的字段执行增量修改，绝不将项目级配置或环境变量覆写进全局文件
func (m *Manager) UpdateGlobal(mutate func(g *Settings)) error {
	base, err := m.LoadGlobalOnly()
	if err != nil {
		return err
	}
	if base == nil {
		base = &Settings{}
	}
	mutate(base)
	return m.SaveGlobal(*base)
}

// SaveProject 保存配置至项目级配置文件 (<cwd>/.gp/settings.json)
func (m *Manager) SaveProject(s Settings) error {
	return m.SaveToFile(m.ProjectPath(), s)
}
