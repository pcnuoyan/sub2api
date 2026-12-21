package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type adminMenuSettingsStub struct {
	SettingRepository
	value string
	err   error
}

func (r adminMenuSettingsStub) GetValue(_ context.Context, key string) (string, error) {
	if key != SettingKeyAdminMenuPermissions {
		return "", ErrSettingNotFound
	}
	return r.value, r.err
}

func TestAdminMenuPermissions(t *testing.T) {
	const valid = `{"request_records":[1,3,3],"account_model_test":[1,5],"other":[1]}`
	for _, tc := range []struct {
		name string
		raw  string
		id   int64
		want []string
	}{
		{"both", valid, 1, []string{"request_records", "account_model_test"}},
		{"records", valid, 3, []string{"request_records"}},
		{"test", valid, 5, []string{"account_model_test"}},
		{"neither", valid, 9, []string{}},
		{"missing_menu", `{"account_model_test":[1]}`, 1, []string{"account_model_test"}},
		{"empty_lists", `{"request_records":[],"account_model_test":[]}`, 1, []string{}},
		{"exact_id", `{"request_records":[9007199254740993]}`, 9007199254740992, []string{}},
		{"unknown_menu", `{"REQUEST_RECORDS":[1]}`, 1, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewSettingService(adminMenuSettingsStub{value: tc.raw}, nil)
			require.Equal(t, tc.want, s.AdminMenuPermissions(t.Context(), tc.id))
		})
	}
}

func TestAdminMenuPermissionsFailClosed(t *testing.T) {
	for _, raw := range []string{
		"", "null", "[]", `{"request_records":[1]`, `{"request_records":[1]}{}`,
		`{"request_records":[],"request_records":[1]}`, `{"request_records":[1,"2"]}`,
		`{"request_records":[1,null]}`, `{"request_records":[1,0]}`, `{"request_records":[1,-2]}`,
		`{"request_records":[1],"account_model_test":null}`, `{"request_records":[1,2.5]}`,
	} {
		s := NewSettingService(adminMenuSettingsStub{value: raw}, nil)
		require.Equal(t, []string{}, s.AdminMenuPermissions(t.Context(), 1), raw)
	}
	for _, err := range []error{ErrSettingNotFound, errors.New("database unavailable")} {
		s := NewSettingService(adminMenuSettingsStub{value: `{"request_records":[1]}`, err: err}, nil)
		require.Equal(t, []string{}, s.AdminMenuPermissions(t.Context(), 1))
	}
}
