package repository

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestContentNumberedPagesShareSnapshot 验证页码跳转复用插入边界及真实计数，且只读取当页预览。
func TestRequestContentNumberedPagesShareSnapshot(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	f := service.RequestContentListFilter{Page: 1, PageSize: 10, Model: "model-a"}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(id\),0\) FROM request_records`).WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(50))
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM request_records r WHERE .*r.requested_model = \$1 AND r.id <= \$2`).WithArgs("model-a", int64(50)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(23))
	rows := sqlmock.NewRows([]string{"record", "preview", "more"})
	for id := int64(50); id > 40; id-- {
		raw, marshalErr := json.Marshal(service.RequestRecord{ID: id, StartedAt: time.Now()})
		require.NoError(t, marshalErr)
		rows.AddRow(raw, "本轮输入", false)
	}
	mock.ExpectQuery(`WITH page_records AS \(SELECT r.\* FROM request_records r WHERE .*r.id <= \$2.*LIMIT \$4 OFFSET \$3\).*FROM page_records r`).WithArgs("model-a", int64(50), int64(0), 10).WillReturnRows(rows).RowsWillBeClosed()
	mock.ExpectCommit()
	page, err := repo.List(context.Background(), f)
	require.NoError(t, err)
	require.Equal(t, 1, page.Page)
	require.EqualValues(t, 23, *page.Total)
	require.EqualValues(t, 3, *page.TotalPages)
	require.True(t, page.HasMore)
	require.Empty(t, page.NextCursor)
	require.Len(t, page.Items, 10)
	require.Equal(t, "本轮输入", page.Items[0].InputPreview)
	require.NotEmpty(t, page.Snapshot)

	// 直接跳末页，不需要逐页拿游标，也不重新取 MAX(id)。
	f.Page, f.Snapshot = 3, page.Snapshot
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT COUNT\(\*\) FROM request_records r WHERE .*r.id <= \$2`).WithArgs("model-a", int64(50)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(23))
	rows = sqlmock.NewRows([]string{"record", "preview", "more"})
	for id := int64(30); id > 27; id-- {
		raw, marshalErr := json.Marshal(service.RequestRecord{ID: id})
		require.NoError(t, marshalErr)
		rows.AddRow(raw, "", false)
	}
	mock.ExpectQuery(`WITH page_records AS .*LIMIT \$4 OFFSET \$3`).WithArgs("model-a", int64(50), int64(20), 10).WillReturnRows(rows).RowsWillBeClosed()
	mock.ExpectCommit()
	last, err := repo.List(context.Background(), f)
	require.NoError(t, err)
	require.Equal(t, 3, last.Page)
	require.Len(t, last.Items, 3)
	require.False(t, last.HasMore)
	require.Equal(t, page.Snapshot, last.Snapshot)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestRequestContentNumberedPagesClampDeletedTail 验证数据减少后回退末页，空结果仍返回真实零计数。
func TestRequestContentNumberedPagesClampDeletedTail(t *testing.T) {
	for _, total := range []int64{12, 0} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		repo := NewRequestContentRepository(db)
		f := service.RequestContentListFilter{Page: 5, PageSize: 10}
		f.Snapshot = encodeContentCursor(recordPageSnapshot{MaxID: 100, Filter: filterFingerprint(f)})
		page, offset, totalPages := 2, int64(10), int64(2)
		if total == 0 {
			page, offset, totalPages = 1, 0, 0
		}
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT COUNT\(\*\) FROM request_records r`).WithArgs(int64(100)).WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(total))
		mock.ExpectQuery(`WITH page_records AS .*LIMIT \$3 OFFSET \$2`).WithArgs(int64(100), offset, 10).WillReturnRows(sqlmock.NewRows([]string{"record", "preview", "more"})).RowsWillBeClosed()
		mock.ExpectCommit()
		result, err := repo.List(context.Background(), f)
		require.NoError(t, err)
		require.Equal(t, page, result.Page)
		require.Equal(t, total, *result.Total)
		require.Equal(t, totalPages, *result.TotalPages)
		require.False(t, result.HasMore)
		require.NoError(t, mock.ExpectationsWereMet())
		db.Close()
	}
}

// TestRequestContentPageSnapshotBindsFilters 阻止将旧筛选或页大小的快照复用到不同列表。
func TestRequestContentPageSnapshotBindsFilters(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	f := service.RequestContentListFilter{Page: 2, PageSize: 10, Model: "model-a"}
	f.Snapshot = encodeContentCursor(recordPageSnapshot{MaxID: 50, Filter: filterFingerprint(f)})
	for _, changed := range []service.RequestContentListFilter{
		{Page: 2, PageSize: 10, Model: "model-b", Snapshot: f.Snapshot},
		{Page: 2, PageSize: 20, Model: "model-a", Snapshot: f.Snapshot},
		{Page: 2, PageSize: 10, Model: "model-a", Snapshot: "bad"},
		{Page: 2, PageSize: 10, Model: "model-a", Snapshot: encodeContentCursor(map[string]any{"max_id": 50})},
		{Page: 2, PageSize: 10, Cursor: "cursor"},
	} {
		_, err = repo.List(context.Background(), changed)
		require.ErrorIs(t, err, service.ErrRequestContentInvalid)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestRequestContentCursorModeDoesNotCount 保留旧游标模式的读取成本与字段语义。
func TestRequestContentCursorModeDoesNotCount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	rows := sqlmock.NewRows([]string{"record", "preview", "more"})
	for id := int64(11); id > 0; id-- {
		raw, marshalErr := json.Marshal(service.RequestRecord{ID: id, StartedAt: time.Now()})
		require.NoError(t, marshalErr)
		rows.AddRow(raw, "", false)
	}
	mock.ExpectQuery(`WITH page_records AS .*LIMIT \$1\)`).WithArgs(11).WillReturnRows(rows).RowsWillBeClosed()
	result, err := repo.List(context.Background(), service.RequestContentListFilter{PageSize: 10})
	require.NoError(t, err)
	require.Nil(t, result.Total)
	require.Nil(t, result.TotalPages)
	require.Zero(t, result.Page)
	require.Empty(t, result.Snapshot)
	require.True(t, result.HasMore)
	require.NotEmpty(t, result.NextCursor)
	require.Len(t, result.Items, 10)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestRequestContentFinishMergesCaptureMetadata 验证完成事件合并状态，而非覆盖开始事件写入的输入状态。
func TestRequestContentFinishMergesCaptureMetadata(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	mock.ExpectBegin()
	expectStandaloneRecordLock(mock, 7)
	raw, _ := json.Marshal(service.RequestRecord{ID: 7, RequestState: "in_progress"})
	mock.ExpectQuery(`SELECT .* FROM request_records r .* FOR UPDATE`).WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"record"}).AddRow(raw))
	mock.ExpectExec(`UPDATE request_records SET original_thread_id`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE request_records SET .*metadata=metadata \|\| \$18::jsonb`).WithArgs(int64(7), nil, nil, nil, nil, nil, nil, nil, "completed", "complete", nil, nil, nil, nil, nil, nil, true, `{"output_state":"tool_only"}`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	err = repo.Finish(context.Background(), 7, &service.RequestRecord{RequestState: "completed", CaptureState: "complete", Stream: true, Metadata: map[string]any{"output_state": "tool_only"}}, nil)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

// TestRequestContentBeginPersistsInputState 验证输入状态与初始记录一起入库。
func TestRequestContentBeginPersistsInputState(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	args := make([]driver.Value, 28)
	for i := range 27 {
		args[i] = sqlmock.AnyArg()
	}
	args[27] = `{"input_state":"tool_continuation"}`
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO request_records\(.*schema_version,metadata\).*\$28::jsonb`).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectExec(`UPDATE request_records SET original_thread_id`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	id, err := repo.Begin(context.Background(), &service.RequestRecord{Metadata: map[string]any{"input_state": "tool_continuation"}}, nil)
	require.NoError(t, err)
	require.EqualValues(t, 7, id)
	require.NoError(t, mock.ExpectationsWereMet())
}
