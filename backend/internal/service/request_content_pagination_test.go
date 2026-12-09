package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type requestContentListValidationRepo struct {
	RequestContentRepository
	filter RequestContentListFilter
	calls  int
}

// List 记录校验后的分页参数，不访问数据库。
func (r *requestContentListValidationRepo) List(_ context.Context, f RequestContentListFilter) (*RequestContentList, error) {
	r.filter = f
	r.calls++
	return &RequestContentList{}, nil
}

// TestRequestContentListValidatesNumberedPagination 验证无效分页在仓库调用前被拒绝。
func TestRequestContentListValidatesNumberedPagination(t *testing.T) {
	repo := &requestContentListValidationRepo{}
	svc := &RequestContentService{repo: repo}
	for _, f := range []RequestContentListFilter{
		{Page: -1},
		{Page: 1000001},
		{Page: 2, Cursor: "cursor"},
		{Snapshot: "snapshot"},
	} {
		_, err := svc.List(context.Background(), f)
		require.ErrorIs(t, err, ErrRequestContentInvalid)
	}
	require.Zero(t, repo.calls)
	_, err := svc.List(context.Background(), RequestContentListFilter{Page: 3, Snapshot: "snapshot"})
	require.NoError(t, err)
	require.Equal(t, 3, repo.filter.Page)
	require.Equal(t, 20, repo.filter.PageSize)
	require.Equal(t, "snapshot", repo.filter.Snapshot)
}
