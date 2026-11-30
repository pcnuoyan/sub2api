package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type modelTestPresetRepo struct {
	*modelTestMemoryRepo
	presets []AccountModelTestPreset
	err     error
	reads   int
}

func (r *modelTestPresetRepo) ListPresets(context.Context) ([]AccountModelTestPreset, error) {
	r.reads++
	return r.presets, r.err
}

func (r *modelTestPresetRepo) RecoverInterrupted(context.Context) error {
	return errors.New("执行器锁不可用")
}

func validTestModelPreset() AccountModelTestPreset {
	return AccountModelTestPreset{PresetKey: "candy", Name: "糖果计算题", PromptKey: "candy", ModelID: "text-model", ModelOptions: []string{"alternative-model"}, ReasoningEffort: "high", ReasoningOptions: []string{"", "high"}, Prompt: "原题目", ExpectedAnswer: "9", Enabled: true, IsDefault: true, SortOrder: 10, UpdatedAt: time.Now().UTC()}
}

// TestAccountModelTestPresetsReadLatestWithoutExecutorLock 确保每次读取实时查询，配置读取与执行器所有权独立。
func TestAccountModelTestPresetsReadLatestWithoutExecutorLock(t *testing.T) {
	repo := &modelTestPresetRepo{modelTestMemoryRepo: newModelTestMemoryRepo(), presets: []AccountModelTestPreset{validTestModelPreset()}}
	svc := NewAccountModelTestService(repo, nil, nil)
	first, err := svc.ListPresets(context.Background())
	require.NoError(t, err)
	require.Equal(t, "原题目", first[0].Prompt)
	require.Equal(t, "text-model", first[0].ModelID, "默认模型允许不在候选列表中")
	repo.presets[0].Prompt = "数据库新题目"
	repo.presets[0].ExpectedAnswer = "12"
	second, err := svc.ListPresets(context.Background())
	require.NoError(t, err)
	require.Equal(t, "数据库新题目", second[0].Prompt)
	require.Equal(t, "12", second[0].ExpectedAnswer)
	require.Equal(t, "原题目", first[0].Prompt)
	require.Equal(t, 2, repo.reads)
}

// TestAccountModelTestPresetsEmptyOrderingAndFailures 验证空配置、稳定排序和存储错误的安全返回。
func TestAccountModelTestPresetsEmptyOrderingAndFailures(t *testing.T) {
	repo := &modelTestPresetRepo{modelTestMemoryRepo: newModelTestMemoryRepo()}
	svc := NewAccountModelTestService(repo, nil, nil)
	presets, err := svc.ListPresets(context.Background())
	require.NoError(t, err)
	require.NotNil(t, presets)
	require.Empty(t, presets)
	a, b := validTestModelPreset(), validTestModelPreset()
	a.PresetKey, b.PresetKey = "zebra", "alpha"
	b.IsDefault = false
	a.ModelOptions = nil
	repo.presets = []AccountModelTestPreset{a, b}
	presets, err = svc.ListPresets(context.Background())
	require.NoError(t, err)
	require.Equal(t, "alpha", presets[0].PresetKey)
	require.NotNil(t, presets[1].ModelOptions)
	repo.presets[0].SortOrder = -10
	presets, err = svc.ListPresets(context.Background())
	require.NoError(t, err)
	require.Equal(t, "zebra", presets[0].PresetKey)
	repo.err = errors.New("secret database error")
	_, err = svc.ListPresets(context.Background())
	require.ErrorIs(t, err, ErrModelTestPresetsUnavailable)
	require.NotContains(t, err.Error(), "secret")
}

// TestAccountModelTestPresetsRejectInvalidConfiguration 防止 SQL 写入的无效调用参数进入页面。
func TestAccountModelTestPresetsRejectInvalidConfiguration(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*AccountModelTestPreset)
	}{
		{"reserved key", func(p *AccountModelTestPreset) { p.PresetKey = "custom" }},
		{"invalid key", func(p *AccountModelTestPreset) { p.PresetKey = "bad/key" }},
		{"long key", func(p *AccountModelTestPreset) { p.PresetKey = strings.Repeat("a", 65) }},
		{"empty name", func(p *AccountModelTestPreset) { p.Name = "  " }},
		{"long name", func(p *AccountModelTestPreset) { p.Name = strings.Repeat("题", 101) }},
		{"disabled", func(p *AccountModelTestPreset) { p.Enabled = false }},
		{"media model", func(p *AccountModelTestPreset) { p.ModelID = "gpt-image-1" }},
		{"spaced model", func(p *AccountModelTestPreset) { p.ModelID = " text-model " }},
		{"empty prompt", func(p *AccountModelTestPreset) { p.Prompt = "  " }},
		{"long prompt", func(p *AccountModelTestPreset) { p.Prompt = strings.Repeat("a", AccountModelTestMaxPrompt+1) }},
		{"unknown prompt type", func(p *AccountModelTestPreset) { p.PromptKey = "unknown" }},
		{"long answer", func(p *AccountModelTestPreset) {
			p.ExpectedAnswer = strings.Repeat("a", AccountModelTestMaxExpectedAnswer+1)
		}},
		{"null answer", func(p *AccountModelTestPreset) { p.ExpectedAnswer = "\x00" }},
		{"invalid candidate", func(p *AccountModelTestPreset) { p.ModelOptions = []string{"whisper-1"} }},
		{"duplicate model", func(p *AccountModelTestPreset) { p.ModelOptions = []string{"text-model", "text-model"} }},
		{"too many models", func(p *AccountModelTestPreset) { p.ModelOptions = make([]string, 101) }},
		{"unknown effort", func(p *AccountModelTestPreset) { p.ReasoningEffort = "invented" }},
		{"empty efforts", func(p *AccountModelTestPreset) { p.ReasoningOptions = nil }},
		{"unsupported effort", func(p *AccountModelTestPreset) { p.ReasoningOptions = []string{"high", "invented"} }},
		{"duplicate effort", func(p *AccountModelTestPreset) { p.ReasoningOptions = []string{"high", "high"} }},
		{"default effort omitted", func(p *AccountModelTestPreset) { p.ReasoningOptions = []string{"low"} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			preset := validTestModelPreset()
			test.change(&preset)
			repo := &modelTestPresetRepo{modelTestMemoryRepo: newModelTestMemoryRepo(), presets: []AccountModelTestPreset{preset}}
			_, err := NewAccountModelTestService(repo, nil, nil).ListPresets(context.Background())
			require.ErrorIs(t, err, ErrModelTestPresetsUnavailable)
		})
	}
	for _, test := range []struct {
		name    string
		presets []AccountModelTestPreset
	}{
		{name: "duplicate key", presets: []AccountModelTestPreset{validTestModelPreset(), validTestModelPreset()}},
		{name: "multiple defaults", presets: func() []AccountModelTestPreset {
			a, b := validTestModelPreset(), validTestModelPreset()
			b.PresetKey = "other"
			return []AccountModelTestPreset{a, b}
		}()},
		{name: "too many presets", presets: make([]AccountModelTestPreset, AccountModelTestMaxPresets+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &modelTestPresetRepo{modelTestMemoryRepo: newModelTestMemoryRepo(), presets: test.presets}
			_, err := NewAccountModelTestService(repo, nil, nil).ListPresets(context.Background())
			require.ErrorIs(t, err, ErrModelTestPresetsUnavailable)
		})
	}
}

// TestAccountModelTestPresetSnapshotSurvivesExecutionAndImport 保留测试时的参考答案并兼容旧版本无预设字段的结果。
func TestAccountModelTestPresetSnapshotSurvivesExecutionAndImport(t *testing.T) {
	repo := newModelTestMemoryRepo()
	received := make(chan string, 1)
	svc := newModelTestService(t, repo, func(_ context.Context, _ int64, _, prompt, _ string) (*ScheduledTestResult, error) {
		received <- prompt
		return &ScheduledTestResult{Status: "success", ResponseText: "9"}, nil
	})
	in := modelTestInput(1)
	in.PresetKey, in.ExpectedAnswer = "candy", "9"
	in.ModelID, in.ReasoningEffort = "gpt-6-astra", "ultra"
	created, err := svc.Create(context.Background(), 1, in)
	require.NoError(t, err)
	require.Equal(t, "candy", created.PresetKey)
	require.Equal(t, "9", created.ExpectedAnswer)
	require.Equal(t, "gpt-6-astra", created.ModelID)
	require.Equal(t, "ultra", created.ReasoningEffort)
	waitModelTestIdle(t, svc)
	require.Equal(t, "题目", <-received)
	data, err := svc.ListResults(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, "9", data.Results[0].ExpectedAnswer)
	require.Equal(t, "ultra", data.Results[0].ReasoningEffort)
	imported := data.Results[0]
	imported.ID, imported.AccountID = uuid.NewString(), 2
	data, err = svc.Import(context.Background(), 2, []AccountModelTestJob{imported})
	require.NoError(t, err)
	require.Equal(t, "candy", data.Results[0].PresetKey)
	require.Equal(t, "9", data.Results[0].ExpectedAnswer)
	require.Equal(t, "ultra", data.Results[0].ReasoningEffort)
	legacy := imported
	legacy.ID, legacy.AccountID, legacy.PresetKey, legacy.ExpectedAnswer = uuid.NewString(), 3, "", ""
	legacy.ReasoningEffort = "high"
	encoded, err := json.Marshal(legacy)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "preset_key")
	require.NotContains(t, string(encoded), "expected_answer")
	data, err = svc.Import(context.Background(), 3, []AccountModelTestJob{legacy})
	require.NoError(t, err)
	require.Empty(t, data.Results[0].PresetKey)
	require.Empty(t, data.Results[0].ExpectedAnswer)
	imported.ExpectedAnswer = strings.Repeat("a", AccountModelTestMaxExpectedAnswer+1)
	_, err = svc.Import(context.Background(), 2, []AccountModelTestJob{imported})
	require.ErrorContains(t, err, "参考答案")
}

// TestAccountModelTestPresetSupportsUltra 验证默认 Ultra 与全部九个协议选项均可作为数据库预设读取。
func TestAccountModelTestPresetSupportsUltra(t *testing.T) {
	preset := validTestModelPreset()
	preset.ModelID = "gpt-6-astra"
	preset.ModelOptions = []string{"gpt-6-astra"}
	preset.ReasoningEffort = "ultra"
	preset.ReasoningOptions = []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}
	repo := &modelTestPresetRepo{modelTestMemoryRepo: newModelTestMemoryRepo(), presets: []AccountModelTestPreset{preset}}
	presets, err := NewAccountModelTestService(repo, nil, nil).ListPresets(context.Background())
	require.NoError(t, err)
	require.Len(t, presets[0].ReasoningOptions, 9)
	require.Equal(t, "gpt-6-astra", presets[0].ModelID)
	require.Equal(t, "ultra", presets[0].ReasoningEffort)
}
