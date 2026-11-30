//go:build modeltestdb

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// openModelTestPresetsDB 仅在回环测试库内创建独立 schema，结束后清理本次测试对象。
func openModelTestPresetsDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("ACCOUNT_MODEL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("需要独立本地 PostgreSQL 测试地址")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Contains(t, []string{"127.0.0.1", "localhost", "::1"}, u.Hostname())
	for _, key := range []string{"host", "hostaddr", "service", "servicefile"} {
		require.Empty(t, u.Query().Get(key), "不允许通过连接参数覆盖回环测试地址")
	}
	rootDB, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, rootDB.Close()) })
	schema := fmt.Sprintf("modeltest_presets_%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = rootDB.ExecContext(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, cleanupErr := rootDB.ExecContext(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, cleanupErr)
	})
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

// TestAccountModelTestPresetsPostgres 验证 SQL 维护的预设、数据库约束及不可变的历史快照。
func TestAccountModelTestPresetsPostgres(t *testing.T) {
	db := openModelTestPresetsDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_, err := db.ExecContext(ctx, `CREATE TABLE users(id BIGINT PRIMARY KEY);
		CREATE TABLE accounts(id BIGINT PRIMARY KEY);
		INSERT INTO users VALUES(1); INSERT INTO accounts VALUES(1),(2)`)
	require.NoError(t, err)
	jobsMigration, err := migrations.FS.ReadFile("900001_custom_account_model_tests.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(jobsMigration))
	require.NoError(t, err)
	presetsMigration, err := migrations.FS.ReadFile("900002_custom_account_model_test_presets.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(presetsMigration))
	require.NoError(t, err)
	repo := NewAccountModelTestRepository(db)
	svc := service.NewAccountModelTestService(repo, nil, nil)
	reset := func(t *testing.T) {
		t.Helper()
		_, resetErr := db.ExecContext(ctx, "TRUNCATE admin_account_model_test_presets")
		require.NoError(t, resetErr)
		_, resetErr = db.ExecContext(ctx, string(presetsMigration))
		require.NoError(t, resetErr)
	}
	read := func(t *testing.T) []service.AccountModelTestPreset {
		t.Helper()
		presets, readErr := svc.ListPresets(ctx)
		require.NoError(t, readErr)
		return presets
	}

	t.Run("初始预设与实时修改", func(t *testing.T) {
		reset(t)
		initial := read(t)
		require.Len(t, initial, 2)
		require.Equal(t, "candy", initial[0].PresetKey)
		require.True(t, initial[0].IsDefault)
		require.Equal(t, "9", initial[0].ExpectedAnswer)
		require.Equal(t, "pelican", initial[1].PresetKey)
		for _, preset := range initial {
			require.Equal(t, "gpt-6-astra", preset.ModelID)
			require.Equal(t, []string{"gpt-6-astra"}, preset.ModelOptions)
			require.Equal(t, "ultra", preset.ReasoningEffort)
			require.Len(t, preset.ReasoningOptions, 9)
			require.Contains(t, preset.ReasoningOptions, "ultra")
		}
		_, updateErr := db.ExecContext(ctx, `UPDATE admin_account_model_test_presets
			SET model_id='test-text-v2', model_options='["test-text-v2","test-text-v3"]',
			    reasoning_effort='high', reasoning_options='["low","high"]',
			    prompt='20-7+3 等于多少？', expected_answer='16', updated_at=CURRENT_TIMESTAMP
			WHERE preset_key='candy'`)
		require.NoError(t, updateErr)
		updated := read(t)[0]
		require.Equal(t, "test-text-v2", updated.ModelID)
		require.Equal(t, []string{"test-text-v2", "test-text-v3"}, updated.ModelOptions)
		require.Equal(t, "high", updated.ReasoningEffort)
		require.Equal(t, []string{"low", "high"}, updated.ReasoningOptions)
		require.Equal(t, "20-7+3 等于多少？", updated.Prompt)
		require.Equal(t, "16", updated.ExpectedAnswer)
		_, repeatErr := db.ExecContext(ctx, string(presetsMigration))
		require.NoError(t, repeatErr)
		require.Equal(t, updated, read(t)[0], "重复迁移不能覆盖 SQL 已修改的配置")
		_, updateErr = db.ExecContext(ctx, `UPDATE admin_account_model_test_presets
			SET reasoning_effort='ultra', reasoning_options='["high","ultra"]'
			WHERE preset_key='candy'`)
		require.NoError(t, updateErr)
		restored := read(t)[0]
		require.Equal(t, "ultra", restored.ReasoningEffort)
		require.Equal(t, []string{"high", "ultra"}, restored.ReasoningOptions)
	})

	t.Run("新增预设使用数据库列默认值", func(t *testing.T) {
		reset(t)
		_, insertErr := db.ExecContext(ctx, `INSERT INTO admin_account_model_test_presets
			(preset_key,name,prompt_key,prompt) VALUES('new-default','新增默认预设','custom','只输出完成')`)
		require.NoError(t, insertErr)
		items := read(t)
		require.Len(t, items, 3)
		preset := items[0]
		require.Equal(t, "new-default", preset.PresetKey)
		require.Equal(t, "gpt-6-astra", preset.ModelID)
		require.Equal(t, []string{"gpt-6-astra"}, preset.ModelOptions)
		require.Equal(t, "ultra", preset.ReasoningEffort)
		require.Len(t, preset.ReasoningOptions, 9)
		require.Contains(t, preset.ReasoningOptions, "ultra")
		require.True(t, preset.Enabled)
		require.False(t, preset.IsDefault, "新增配置不能自动抢占页面默认预设")
	})

	t.Run("启用过滤与稳定排序", func(t *testing.T) {
		reset(t)
		_, updateErr := db.ExecContext(ctx, `UPDATE admin_account_model_test_presets SET is_default=FALSE;
			UPDATE admin_account_model_test_presets SET enabled=FALSE WHERE preset_key='candy';
			INSERT INTO admin_account_model_test_presets(preset_key,name,prompt_key,model_id,prompt,sort_order)
			VALUES('alpha','字母题','custom','test-text','输出 A',20),('beta','字母题二','custom','test-text','输出 B',20)`)
		require.NoError(t, updateErr)
		items := read(t)
		require.Len(t, items, 3)
		require.Equal(t, []string{"alpha", "beta", "pelican"}, []string{items[0].PresetKey, items[1].PresetKey, items[2].PresetKey})
		_, updateErr = db.ExecContext(ctx, "UPDATE admin_account_model_test_presets SET enabled=FALSE")
		require.NoError(t, updateErr)
		require.Empty(t, read(t), "所有配置停用后不能回退到固定题目")
	})

	t.Run("数据库约束拒绝非法配置", func(t *testing.T) {
		reset(t)
		cases := map[string]string{
			"两个默认预设":    "is_default=TRUE WHERE preset_key='pelican'",
			"停用默认预设":    "enabled=FALSE WHERE preset_key='candy'",
			"模型候选不是数组":  "model_options='{}'::jsonb WHERE preset_key='candy'",
			"推理候选不是数组":  "reasoning_options='{}'::jsonb WHERE preset_key='candy'",
			"不支持的推理强度":  "reasoning_effort='unknown' WHERE preset_key='candy'",
			"推理候选含未知值":  "reasoning_options='[\"\",\"unknown\"]'::jsonb WHERE preset_key='candy'",
			"默认推理不在候选内": "reasoning_effort='high',reasoning_options='[\"low\"]'::jsonb WHERE preset_key='candy'",
			"空推理候选":     "reasoning_options='[]'::jsonb WHERE preset_key='candy'",
			"空白题目":      "prompt='   ' WHERE preset_key='candy'",
			"超长参考答案":    "expected_answer=repeat('a',4097) WHERE preset_key='candy'",
			"保留标识":      "preset_key='custom' WHERE preset_key='candy'",
		}
		for name, clause := range cases {
			t.Run(name, func(t *testing.T) {
				_, updateErr := db.ExecContext(ctx, "UPDATE admin_account_model_test_presets SET "+clause)
				require.Error(t, updateErr)
				require.Len(t, read(t), 2, "失败的修改不能破坏原配置")
			})
		}
	})

	t.Run("服务层拒绝坏数组和媒体模型", func(t *testing.T) {
		cases := map[string]string{
			"模型数组含数字": "model_options='[123]'::jsonb",
			"模型候选重复":  "model_options='[\"gpt-6-astra\",\"gpt-6-astra\"]'::jsonb",
			"推理候选重复":  "reasoning_options='[\"ultra\",\"ultra\"]'::jsonb",
			"媒体模型":    "model_id='image-test'",
		}
		for name, clause := range cases {
			t.Run(name, func(t *testing.T) {
				reset(t)
				_, updateErr := db.ExecContext(ctx, "UPDATE admin_account_model_test_presets SET "+clause+" WHERE preset_key='candy'")
				require.NoError(t, updateErr)
				_, readErr := svc.ListPresets(ctx)
				require.ErrorIs(t, readErr, service.ErrModelTestPresetsUnavailable)
			})
		}
	})

	t.Run("已有结果保留原题和参考答案", func(t *testing.T) {
		reset(t)
		preset := read(t)[0]
		created := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
		finished := created.Add(time.Millisecond)
		job := service.AccountModelTestJob{ID: uuid.NewString(), AccountID: 1, AccountName: "本地测试账号", Platform: "openai", ModelID: preset.ModelID, Prompt: preset.Prompt, PromptKey: preset.PromptKey, ReasoningEffort: preset.ReasoningEffort, PresetKey: preset.PresetKey, ExpectedAnswer: preset.ExpectedAnswer, Status: "success", ResponseText: "9", CreatedAt: created, FinishedAt: &finished, Persisted: true}
		legacy := job
		legacy.ID, legacy.AccountID, legacy.PresetKey, legacy.ExpectedAnswer = uuid.NewString(), 2, "", ""
		require.NoError(t, repo.SaveResults(ctx, 1, []service.AccountModelTestJob{job, legacy}))
		_, updateErr := db.ExecContext(ctx, "UPDATE admin_account_model_test_presets SET prompt='新题目', expected_answer='16', model_id='test-text-v2' WHERE preset_key='candy'")
		require.NoError(t, updateErr)
		results, readErr := repo.ListResults(ctx, 1)
		require.NoError(t, readErr)
		require.ElementsMatch(t, []service.AccountModelTestJob{job, legacy}, results.Results, "配置更新不能改写历史快照，旧格式仍可读取")
		for _, result := range results.Results {
			require.Equal(t, "gpt-6-astra", result.ModelID)
			require.Equal(t, "ultra", result.ReasoningEffort, "Ultra 应按原协议值保存和读取")
		}
	})

	t.Run("配置示例默认回滚", func(t *testing.T) {
		reset(t)
		before := read(t)
		example, readErr := os.ReadFile(filepath.Join("..", "..", "..", "docs", "custom", "account-model-test-presets.sql"))
		require.NoError(t, readErr)
		_, execErr := db.ExecContext(ctx, string(example))
		require.NoError(t, execErr)
		require.Equal(t, before, read(t), "示例 SQL 中的 ROLLBACK 必须恢复全部字段")
	})
}
