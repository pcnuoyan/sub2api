package service

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	AccountModelTestMaxPresets        = 100
	AccountModelTestMaxExpectedAnswer = 4096
)

var (
	ErrModelTestPresetsUnavailable = errors.New("测试预设配置不可用，请检查数据库配置后重试")
	modelTestPresetKeyPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
)

// AccountModelTestPreset 保存全体管理员共享的测试默认参数；历史任务保留自己的参数快照。
type AccountModelTestPreset struct {
	PresetKey        string    `json:"preset_key"`
	Name             string    `json:"name"`
	PromptKey        string    `json:"prompt_key"`
	ModelID          string    `json:"model_id"`
	ModelOptions     []string  `json:"model_options"`
	ReasoningEffort  string    `json:"reasoning_effort"`
	ReasoningOptions []string  `json:"reasoning_options"`
	Prompt           string    `json:"prompt"`
	ExpectedAnswer   string    `json:"expected_answer"`
	Enabled          bool      `json:"enabled"`
	IsDefault        bool      `json:"is_default"`
	SortOrder        int       `json:"sort_order"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// validModelTestPresetKey 区分数据库预设标识与页面保留的自定义选项。
func validModelTestPresetKey(key string) bool {
	return key != "custom" && modelTestPresetKeyPattern.MatchString(key)
}

// validateModelTestPresetSnapshot 允许旧任务缺少预设标识，但限制新增快照字段的长度和编码。
func validateModelTestPresetSnapshot(key, expectedAnswer string) error {
	if key != "" && !validModelTestPresetKey(key) {
		return errors.New("测试预设标识无效")
	}
	if len(expectedAnswer) > AccountModelTestMaxExpectedAnswer || !utf8.ValidString(expectedAnswer) || strings.ContainsRune(expectedAnswer, 0) {
		return errors.New("参考答案无效或超过 4 KiB")
	}
	return nil
}

// validateAccountModelTestPreset 在 SQL 维护配置后检查完整调用契约，避免返回无法执行的预设。
func validateAccountModelTestPreset(preset AccountModelTestPreset) error {
	if !validModelTestPresetKey(preset.PresetKey) || strings.TrimSpace(preset.Name) == "" || utf8.RuneCountInString(preset.Name) > 100 || !utf8.ValidString(preset.Name) || strings.IndexFunc(preset.Name, unicode.IsControl) >= 0 || !preset.Enabled {
		return ErrModelTestPresetsUnavailable
	}
	in := AccountModelTestInput{AccountID: 1, ModelID: preset.ModelID, Prompt: preset.Prompt, PromptKey: preset.PromptKey, ReasoningEffort: preset.ReasoningEffort, PresetKey: preset.PresetKey, ExpectedAnswer: preset.ExpectedAnswer}
	if err := validateAccountModelTestInput(&in); err != nil || in.ModelID != preset.ModelID || in.ReasoningEffort != preset.ReasoningEffort || !utf8.ValidString(preset.Prompt) || strings.ContainsRune(preset.Prompt, 0) {
		return ErrModelTestPresetsUnavailable
	}
	if len(preset.ModelOptions) > 100 || len(preset.ReasoningOptions) == 0 || len(preset.ReasoningOptions) > 9 {
		return ErrModelTestPresetsUnavailable
	}
	models := make(map[string]bool, len(preset.ModelOptions))
	for _, model := range preset.ModelOptions {
		candidate := in
		candidate.ModelID = model
		if err := validateAccountModelTestInput(&candidate); err != nil || candidate.ModelID != model || models[model] {
			return ErrModelTestPresetsUnavailable
		}
		models[model] = true
	}
	efforts := make(map[string]bool, len(preset.ReasoningOptions))
	for _, effort := range preset.ReasoningOptions {
		candidate := in
		candidate.ReasoningEffort = effort
		if err := validateAccountModelTestInput(&candidate); err != nil || candidate.ReasoningEffort != effort || efforts[effort] {
			return ErrModelTestPresetsUnavailable
		}
		efforts[effort] = true
	}
	if !efforts[preset.ReasoningEffort] {
		return ErrModelTestPresetsUnavailable
	}
	return nil
}

// ListPresets 每次请求读取当前配置，不依赖执行器锁，也不以代码常量代替不可用的数据库配置。
func (s *AccountModelTestService) ListPresets(ctx context.Context) ([]AccountModelTestPreset, error) {
	presets, err := s.repo.ListPresets(ctx)
	if err != nil || len(presets) > AccountModelTestMaxPresets {
		return nil, ErrModelTestPresetsUnavailable
	}
	out := make([]AccountModelTestPreset, 0, len(presets))
	keys := make(map[string]bool, len(presets))
	hasDefault := false
	for _, preset := range presets {
		if err := validateAccountModelTestPreset(preset); err != nil || keys[preset.PresetKey] || (preset.IsDefault && hasDefault) {
			return nil, ErrModelTestPresetsUnavailable
		}
		keys[preset.PresetKey] = true
		hasDefault = hasDefault || preset.IsDefault
		if preset.ModelOptions == nil {
			preset.ModelOptions = []string{}
		}
		out = append(out, preset)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder == out[j].SortOrder {
			return out[i].PresetKey < out[j].PresetKey
		}
		return out[i].SortOrder < out[j].SortOrder
	})
	return out, nil
}
