package repository

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestRequestTurnRetryBackoff 验证新续轮快速重试、旧缺来源任务退避及关联窗口边界。
func TestRequestTurnRetryBackoff(t *testing.T) {
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		age, delay time.Duration
	}{
		{"new", 0, 2 * time.Second},
		{"ten_seconds", 10 * time.Second, 10 * time.Second},
		{"minute", time.Minute, 30 * time.Second},
		{"ten_minutes", 10 * time.Minute, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, now.Add(tc.delay), nextTurnAssociationRetry(now.Add(-tc.age), now.Add(time.Hour), now))
		})
	}
	deadline := now.Add(time.Second)
	require.Equal(t, deadline, nextTurnAssociationRetry(now.Add(-time.Hour), deadline, now))
	require.Equal(t, now, nextTurnAssociationRetry(now.Add(-24*time.Hour), now, now))
}
