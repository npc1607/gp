package print

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"gp/internal/agent"
	"gp/internal/ai"
	_ "gp/internal/ai/providers/anthropic"
	"gp/internal/ai/providers/openai"
	"gp/internal/core/auth"
	"gp/internal/core/resources"
	"gp/internal/core/session"
	"gp/internal/core/settings"
	"gp/internal/core/storage"
	"gp/internal/core/storage/sqlite"
	"gp/internal/extensions"
	"gp/internal/extensions/js"
	"gp/internal/mcp"
	"gp/internal/modes/subagent"
	"gp/internal/tools"
	"gp/internal/tools/builtin"
	"time"
)

const defaultModel = settings.DefaultModel

// RunnerOptions 配置 Print 模式的参数
type RunnerOptions struct {
	ModelName     string
	BaseURL       string
	APIKey        string
	Cwd           string
	DBPath        string
	Storage       storage.Storage
	ToolAllowlist []string
	Writer        io.Writer
	Provider      ai.Provider
	SettingsMgr   *settings.Manager
	Settings      *settings.Settings
	// HomeDir 可选：覆盖用户 Home 目录（供测试隔离 ~/.gp 下配置），为空时使用 os.UserHomeDir()
	HomeDir string
}

// Runner Print 模式运行器
type Runner struct {
	opts RunnerOptions
}

// NewRunner 创建 Print 模式运行器
func NewRunner(opts RunnerOptions) *Runner {
	return &Runner{opts: opts}
}

// Run 执行一次性命令行推理交互，流式直出模型文本
func (r *Runner) Run(ctx context.Context, prompt string) error {
	trimmedPrompt := strings.TrimSpace(prompt)
	if trimmedPrompt == "" {
		return fmt.Errorf("prompt is required in print mode")
	}

	cwd := r.opts.Cwd
	if cwd == "" {
		if dir, err := os.Getwd(); err == nil {
			cwd = dir
		} else {
			cwd = "."
		}
	}

	cfg := r.resolveSettings(cwd)

	homeDir := r.opts.HomeDir
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	authStore := auth.NewStore(homeDir)

	modelName := r.resolveModelName(cfg)
	baseURL := r.resolveBaseURL(cfg)
	apiKey := r.resolveAPIKey(cfg)
	inferred := authStore.ResolveProviderForModel(modelName)
	if inferred != "" {
		explicitKey := r.opts.APIKey != "" || (cfg != nil && cfg.APIKey != "")
		if apiKey == "" || !explicitKey {
			if k, u, _, ok := authStore.ResolveCredential(inferred); ok {
				apiKey = k
				if u != "" {
					baseURL = u
				}
			}
		}
	}

	outWriter := r.opts.Writer
	if outWriter == nil {
		outWriter = os.Stdout
	}

	prov := r.opts.Provider
	if prov == nil {
		prov = ai.CreateProviderFromPlugins(inferred, apiKey, baseURL, modelName)
		if prov == nil {
			prov = openai.NewProvider(apiKey, baseURL)
		}
	}

	reg, err := r.resolveRegistry(cwd, cfg)
	if err != nil {
		return fmt.Errorf("resolve registry: %w", err)
	}

	var extDirs, disabledExts []string
	var allowDestructive bool
	if cfg != nil {
		extDirs = append([]string(nil), cfg.ExtensionDirs...)
		disabledExts = append([]string(nil), cfg.DisabledExtensions...)
		allowDestructive = cfg.ExtensionAllowDestructive
	}
	extReg := extensions.NewRegistry(extensions.RegistryConfig{
		Load: extensions.LoadOptions{
			Cwd:                cwd,
			HomeDir:            homeDir,
			ExtraDirs:          extDirs,
			DisabledExtensions: disabledExts,
		},
		AuthStore:        authStore,
		AllowDestructive: allowDestructive,
	})
	defer extReg.CloseAll()

	if len(extReg.ListStatus()) > 0 {
		allowDiscover := allowlistIncludes(r.opts.ToolAllowlist, "ext_discover")
		allowDescribe := allowlistIncludes(r.opts.ToolAllowlist, "ext_describe")
		allowCall := allowlistIncludes(r.opts.ToolAllowlist, "ext_call")
		_ = extensions.RegisterToolsFiltered(reg, extReg, allowDiscover, allowDescribe, allowCall)
	}

	// 接线真实子 Agent 执行器，避免 subagent 工具退化为空回执 stub
	if err := subagent.WireRunner(reg, prov, modelName, cwd); err != nil {
		_ = err // 子 Agent 不可用时降级为内置 stub，不阻塞主流程
	}

	ag := agent.NewAgent("cli-print", "assistant", prov, modelName, reg)
	ag.SetCwd(cwd)
	if cfg != nil {
		provName := ""
		if prov != nil {
			provName = prov.Name()
		}
		rawThink := cfg.ResolveThinkingLevel(provName, modelName)
		effThink := ai.NormalizeThinkingLevel(ai.ResolveThinkingProfile(prov, provName, modelName), rawThink)
		ag.SetThinkingLevel(effThink)
	}

	resLoader := resources.NewResourceLoader(cwd, homeDir)
	if cfg != nil {
		resLoader.SetExtraSkillDirs(cfg.SkillDirs)
		resLoader.SetDisabledSkills(cfg.DisabledSkills)
		resLoader.SetUnregisteredSkills(cfg.UnregisteredSkills)
	}
	baseSysPrompt := ""
	if cfg != nil {
		baseSysPrompt = cfg.SystemPrompt
	}
	if sysPrompt := strings.TrimSpace(resLoader.BuildSystemPrompt(baseSysPrompt)); sysPrompt != "" {
		ag.SetSystemPrompt(sysPrompt)
	}
	if extReg != nil {
		ag.RegisterPromptContributors(agent.NewFuncPromptContributor(
			"extensions.directory",
			20,
			nil,
			func(agent.PromptContext) string {
				return extReg.RenderDirectoryPrompt()
			},
		))
	}

	store := r.opts.Storage
	var shouldCloseStore bool
	if store == nil && r.opts.DBPath != "" {
		if s, err := sqlite.Open(r.opts.DBPath); err == nil {
			store = s
			shouldCloseStore = true
		}
	}
	if store != nil {
		if shouldCloseStore {
			defer store.Close()
		}
		sessID := fmt.Sprintf("session_%d", time.Now().UnixNano())
		st, err := session.NewSessionTree(sessID, store)
		if err == nil {
			ag.SetSessionTree(st)
			ag.SetStorage(store)
		}
	}

	var wroteAny bool
	ag.SetStreamHandler(func(chunk ai.StreamChunk) {
		if chunk.DeltaText != "" {
			_, _ = io.WriteString(outWriter, chunk.DeltaText)
			wroteAny = true
			if flusher, ok := outWriter.(interface{ Flush() error }); ok {
				_ = flusher.Flush()
			}
		}
	})

	_, promptErr := ag.Prompt(ctx, trimmedPrompt)
	if promptErr != nil {
		return promptErr
	}

	if wroteAny {
		_, _ = io.WriteString(outWriter, "\n")
	}

	return nil
}

func (r *Runner) resolveRegistry(cwd string, cfg *settings.Settings) (*tools.Registry, error) {
	reg, err := builtin.NewDefaultRegistry()
	if err != nil {
		return nil, fmt.Errorf("initialize builtin tools: %w", err)
	}

	if len(r.opts.ToolAllowlist) == 0 && cfg != nil && len(cfg.DefaultTools) > 0 {
		reg = reg.ScopedRegistry(cfg.DefaultTools)
	}

	homeDir := r.opts.HomeDir
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	_, _ = mcp.AutoConnectAndRegister(context.Background(), cwd, homeDir, reg)
	_, _ = js.LoadExtensions(cwd, homeDir, reg)

	if len(r.opts.ToolAllowlist) > 0 {
		reg = reg.ScopedRegistry(r.opts.ToolAllowlist)
	}
	return reg, nil
}

func allowlistIncludes(allowlist []string, target string) bool {
	if len(allowlist) == 0 {
		return true
	}
	for _, item := range allowlist {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

func (r *Runner) resolveSettings(cwd string) *settings.Settings {
	if r.opts.Settings != nil {
		s := r.opts.Settings.Clone()
		return &s
	}
	mgr := r.opts.SettingsMgr
	if mgr == nil {
		mgr = settings.NewManager(cwd)
	}
	if cfg, err := mgr.Load(); err == nil {
		return cfg
	}
	d := settings.DefaultSettings()
	return &d
}

func (r *Runner) resolveModelName(cfg ...*settings.Settings) string {
	var c *settings.Settings
	if len(cfg) > 0 {
		c = cfg[0]
	} else {
		c = r.resolveSettings(r.opts.Cwd)
	}
	if r.opts.ModelName != "" {
		return r.opts.ModelName
	}
	if c != nil && c.Model != "" {
		return c.Model
	}
	if val := os.Getenv("GP_MODEL"); val != "" {
		return val
	}
	if val := os.Getenv("PI_MODEL"); val != "" {
		return val
	}
	return defaultModel
}

func (r *Runner) resolveBaseURL(cfg ...*settings.Settings) string {
	var c *settings.Settings
	if len(cfg) > 0 {
		c = cfg[0]
	} else {
		c = r.resolveSettings(r.opts.Cwd)
	}
	if r.opts.BaseURL != "" {
		return r.opts.BaseURL
	}
	if c != nil && c.BaseURL != "" {
		return c.BaseURL
	}
	if val := os.Getenv("GP_BASE_URL"); val != "" {
		return val
	}
	if val := os.Getenv("OPENAI_BASE_URL"); val != "" {
		return val
	}
	return settings.DefaultBaseURL
}

func (r *Runner) resolveAPIKey(cfg ...*settings.Settings) string {
	var c *settings.Settings
	if len(cfg) > 0 {
		c = cfg[0]
	} else {
		c = r.resolveSettings(r.opts.Cwd)
	}
	if r.opts.APIKey != "" {
		return r.opts.APIKey
	}
	if c != nil && c.APIKey != "" {
		return c.APIKey
	}
	if val := os.Getenv("GP_API_KEY"); val != "" {
		return val
	}
	if val := os.Getenv("OPENAI_API_KEY"); val != "" {
		return val
	}
	return ""
}
