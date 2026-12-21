package migrations

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminMenuPermissionsMigration(t *testing.T) {
	content, err := FS.ReadFile("900009_custom_admin_menu_permissions.sql")
	require.NoError(t, err)
	sql := strings.Join(strings.Fields(string(content)), " ")

	// 已有实例只选择首位有效管理员。空库要等安装流程取得真实的初始管理员 ID。
	require.Contains(t, sql, "SELECT id FROM users WHERE role = 'admin' AND status = 'active' AND deleted_at IS NULL ORDER BY id ASC LIMIT 1")
	require.Contains(t, sql, "SELECT 'admin_menu_permissions', json_build_object('request_records', ids, 'account_model_test', ids)::text")
	require.Contains(t, sql, "WHERE EXISTS (SELECT 1 FROM users) ON CONFLICT (key) DO NOTHING")
	require.Contains(t, sql, "FROM settings WHERE key = 'admin_menu_permissions' ON CONFLICT (setting_key) DO NOTHING")
}
