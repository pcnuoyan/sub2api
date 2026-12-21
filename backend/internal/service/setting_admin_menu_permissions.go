package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"

	"github.com/tidwall/gjson"
)

const (
	SettingKeyAdminMenuPermissions = "admin_menu_permissions"
	AdminMenuRequestRecords        = "request_records"
	AdminMenuAccountModelTest      = "account_model_test"
)

// AdminMenuPermissions 仅返回当前管理员获准的受控菜单，不向客户端暴露其他人的 ID。
// 每次读取数据库，确保手工撤权后下一次请求即生效。调用方负责验证管理员身份。
func (s *SettingService) AdminMenuPermissions(ctx context.Context, userID int64) []string {
	granted := []string{}
	if s == nil || s.settingRepo == nil || userID <= 0 {
		return granted
	}
	raw, err := s.settingRepo.GetValue(ctx, SettingKeyAdminMenuPermissions)
	if err != nil {
		return granted
	}

	// JSON 重复键会造成同一名单有多种解释，拒绝使用有歧义或不完整的解析结果。
	var lists map[string][]int64
	if json.Unmarshal([]byte(raw), &lists) != nil || lists == nil || hasDuplicateJSONObjectKeys(gjson.Parse(raw)) {
		slog.WarnContext(ctx, "管理员菜单权限配置无效，拒绝访问受控菜单")
		return granted
	}
	for _, ids := range lists {
		if ids == nil || slices.ContainsFunc(ids, func(id int64) bool { return id <= 0 }) {
			slog.WarnContext(ctx, "管理员菜单权限名单必须为正整数数组，拒绝访问受控菜单")
			return granted
		}
	}
	for _, code := range []string{AdminMenuRequestRecords, AdminMenuAccountModelTest} {
		if slices.Contains(lists[code], userID) {
			granted = append(granted, code)
		}
	}
	return granted
}
