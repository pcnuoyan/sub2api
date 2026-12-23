package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestRequestContentFinishDoesNotRecreateDeletedRecord(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(int64(7)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT turn_id FROM request_records").WithArgs(int64(7)).WillReturnError(sql.ErrNoRows)
	mock.ExpectRollback()
	err = repo.Finish(context.Background(), 7, &service.RequestRecord{}, nil)
	require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestRequestContentRetentionVersionConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	record := service.RequestRecord{ID: 7, RetentionVersion: 2}
	raw, _ := json.Marshal(record)
	mock.ExpectBegin()
	expectStandaloneRecordLock(mock, 7)
	mock.ExpectQuery("SELECT .* FROM request_records r .* FOR UPDATE").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"record"}).AddRow(raw))
	mock.ExpectRollback()
	version := 1
	_, err = repo.UpdateRetention(context.Background(), 7, 1, service.RequestContentRetentionUpdate{Version: &version, Mode: "permanent"})
	require.ErrorIs(t, err, service.ErrRequestContentConflict)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRequestContentRetentionRejectsExpiryWhileWaitingForLock(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	expired := time.Now().Add(-time.Second)
	record := service.RequestRecord{ID: 7, RetentionVersion: 2, ExpiresAt: &expired}
	raw, _ := json.Marshal(record)
	mock.ExpectBegin()
	expectStandaloneRecordLock(mock, 7)
	mock.ExpectQuery("SELECT .* FROM request_records r .* FOR UPDATE").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"record"}).AddRow(raw))
	mock.ExpectQuery("SELECT clock_timestamp").WillReturnRows(sqlmock.NewRows([]string{"now"}).AddRow(time.Now()))
	mock.ExpectRollback()
	version := 2
	_, err = repo.UpdateRetention(context.Background(), 7, 1, service.RequestContentRetentionUpdate{Version: &version, Mode: "permanent"})
	require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRequestContentFinishPersistsActualStreamAndChecksExpiry(t *testing.T) {
	for _, affected := range []int64{0, 1} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		repo := NewRequestContentRepository(db)
		mock.ExpectBegin()
		expectStandaloneRecordLock(mock, 7)
		raw, _ := json.Marshal(service.RequestRecord{ID: 7, RequestState: "in_progress"})
		mock.ExpectQuery("SELECT .* FROM request_records r .* FOR UPDATE").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"record"}).AddRow(raw))
		mock.ExpectExec("UPDATE request_records SET original_thread_id").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec(`UPDATE request_records SET .*stream=\$17.*metadata=metadata \|\| \$18::jsonb.*expires_at>clock_timestamp\(\)`).WithArgs(int64(7), nil, nil, nil, nil, nil, nil, nil, "completed", "complete", nil, nil, nil, nil, nil, nil, true, "{}").WillReturnResult(sqlmock.NewResult(0, affected))
		if affected == 0 {
			mock.ExpectRollback()
		} else {
			mock.ExpectCommit()
		}
		err = repo.Finish(context.Background(), 7, &service.RequestRecord{RequestState: "completed", CaptureState: "complete", Stream: true}, nil)
		if affected == 0 {
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
		} else {
			require.NoError(t, err)
		}
		require.NoError(t, mock.ExpectationsWereMet())
		db.Close()
	}
}

func TestRequestContentCleanupUsesDatabaseClock(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	mock.ExpectBegin()
	mock.ExpectExec(`WITH due AS .*expires_at<=NOW\(\).*FOR UPDATE SKIP LOCKED.*UPDATE request_turns`).WithArgs(500).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`WITH due AS MATERIALIZED .*r.turn_id IS NULL AND r.expires_at<=NOW\(\).*parents AS MATERIALIZED .*FOR UPDATE SKIP LOCKED.*FOR UPDATE OF r SKIP LOCKED`).
		WithArgs(500).WillReturnRows(sqlmock.NewRows([]string{"id", "active_turn_id"}).AddRow(7, nil).AddRow(8, nil))
	mock.ExpectExec(`DELETE FROM request_record_contents`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`UPDATE request_records SET deleted_at=COALESCE`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`UPDATE request_record_links SET relation_state='expired'`).WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec(`WITH due AS .*purge_after<=NOW\(\).*DELETE FROM request_records`).WithArgs(500).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`DELETE FROM request_turns t WHERE t.deleted_at IS NOT NULL AND t.purge_after<=NOW\(\)`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()
	deleted, err := repo.Cleanup(context.Background(), 500)
	require.NoError(t, err)
	require.EqualValues(t, 2, deleted)
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestRequestContentListCursorBindsConditions(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	f := service.RequestContentListFilter{PageSize: 20, Model: "model-a"}
	f.Cursor = encodeContentCursor(recordCursor{Time: time.Now(), ID: 7, Filter: filterFingerprint(f)})
	f.Model = "model-b"
	_, err = repo.List(context.Background(), f)
	require.ErrorIs(t, err, service.ErrRequestContentInvalid)
	require.NoError(t, mock.ExpectationsWereMet())
}
func TestRequestContentContentsPageDoesNotSplitUnicode(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	record := service.RequestRecord{ID: 7}
	raw, _ := json.Marshal(record)
	text := strings.Repeat("中", 32769)
	mock.ExpectQuery("SELECT .* FROM request_records r WHERE id").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"record"}).AddRow(raw))
	columns := []string{"id", "record_id", "direction", "part_index", "content_type", "text_content", "observed_chars", "observed_bytes", "stored_chars", "stored_bytes", "is_truncated", "created_at", "output_phase"}
	mock.ExpectQuery("SELECT c.id,c.record_id").WithArgs(int64(7), "input", 0, 0, 32769).WillReturnRows(sqlmock.NewRows(columns).AddRow(1, 7, "input", 0, "text", text, 32769, 98307, 32769, 98307, false, time.Now(), nil))
	page, err := repo.Contents(context.Background(), 7, "input", "")
	require.NoError(t, err)
	require.True(t, page.HasMore)
	require.Len(t, []rune(*page.Items[0].TextContent), 32768)
	require.False(t, page.Items[0].TextComplete)
	var cursor contentCursor
	require.NoError(t, decodeContentCursor(page.NextCursor, &cursor))
	require.Equal(t, 32768, cursor.Offset)
	require.NoError(t, mock.ExpectationsWereMet())
}

// expectStandaloneRecordLock 验证独立调用先取得咨询锁，再确定是否需要父提问锁。
func expectStandaloneRecordLock(mock sqlmock.Sqlmock, id int64) {
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT turn_id FROM request_records").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"turn_id"}).AddRow(nil))
}
func TestRequestContentMalformedConfigFailsClosed(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewRequestContentRepository(db)
	for _, value := range []string{`{"version":1,"enabled":true}`, `{"version":1,"enabled":null,"retention_days":30}`, `{"version":1,"enabled":true,"retention_days":0}`, `{"version":1,"enabled":true,"retention_days":30,"max_text_bytes":null}`, `{"version":1,"enabled":true,"retention_days":30,"max_text_bytes":0}`} {
		mock.ExpectQuery("SELECT value FROM settings").WithArgs(service.RequestContentConfigKey).WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(value))
		_, err = repo.GetConfig(context.Background())
		require.Error(t, err)
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
