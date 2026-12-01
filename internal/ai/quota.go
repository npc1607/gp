package ai

import (
	"context"
	"time"
)

// QuotaBucket 描述单个配额子桶明细（如套餐基础包、资源包、专属包或组织共享池）
type QuotaBucket struct {
	Name      string  // 可读名称（如 "套餐内 Credits"、"资源包"、"组织共享池"）
	Kind      string  // 规范分类（如 "plan" | "sota" | "pack" | "shared"）
	Used      float64 // 已用额度
	Total     float64 // 总额度（Unlimited=true 时可为 -1/0）
	Remaining float64 // 剩余额度
	Unlimited bool    // 是否不限额
	Available bool    // 是否当前可用
	ExpiresAt string  // 可选到期日期（如 "2026-12-31"）
}

// QuotaSnapshot 描述通用账号或厂商配额用量快照（状态栏映射与 /usage 明细共用）
type QuotaSnapshot struct {
	Provider  string        // 厂商标识（如 "qoder"）
	Source    string        // 查询来源（如命中接口路径）
	Label     string        // 状态栏前缀标签（如 "org" 表示当前使用组织共享池，"" 表示个人额度）
	Unit      string        // 展示单位后缀（如 "cr"）
	Used      float64       // 当前生效主展示已用额度
	Total     float64       // 当前生效主展示总额度
	Remaining float64       // 当前生效主展示剩余额度
	Unlimited bool          // 是否不限额
	Buckets   []QuotaBucket // 分桶明细列表（个人各包 + 组织共享池）
	FetchedAt time.Time     // 查询时间
}

// QuotaCapable 可选扩展接口：支持按周期/账号配额或 Credits 计费的 Provider 可实现该接口
type QuotaCapable interface {
	FetchQuota(ctx context.Context) (*QuotaSnapshot, error)
}
