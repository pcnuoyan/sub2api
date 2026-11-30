package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// ListPresets 直接读取启用的共享预设；多取一条使服务层能识别超限配置，避免静默截断。
func (r *accountModelTestRepository) ListPresets(ctx context.Context) ([]service.AccountModelTestPreset, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(ctx, `SELECT preset_key, name, prompt_key, model_id, model_options,
		reasoning_effort, reasoning_options, prompt, expected_answer, enabled, is_default, sort_order, updated_at
		FROM admin_account_model_test_presets WHERE enabled = TRUE ORDER BY sort_order, preset_key LIMIT $1`, service.AccountModelTestMaxPresets+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	presets := make([]service.AccountModelTestPreset, 0)
	for rows.Next() {
		var preset service.AccountModelTestPreset
		var models, efforts []byte
		if err := rows.Scan(&preset.PresetKey, &preset.Name, &preset.PromptKey, &preset.ModelID, &models, &preset.ReasoningEffort, &efforts, &preset.Prompt, &preset.ExpectedAnswer, &preset.Enabled, &preset.IsDefault, &preset.SortOrder, &preset.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(models, &preset.ModelOptions); err != nil {
			return nil, err
		}
		if preset.ModelOptions == nil {
			return nil, errors.New("模型候选配置必须是 JSON 数组")
		}
		if err := json.Unmarshal(efforts, &preset.ReasoningOptions); err != nil {
			return nil, err
		}
		presets = append(presets, preset)
	}
	return presets, rows.Err()
}
