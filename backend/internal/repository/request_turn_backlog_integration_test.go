package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// backlogTurnFixture 模拟已完成但超过关联窗口仍未处理的调用，保留原有三十天期限。
func backlogTurnFixture(t *testing.T, repo *requestContentRepository, rec service.RequestRecord, withInput bool) int64 {
	t.Helper()
	rec.StartedAt = rec.StartedAt.Add(-26 * time.Hour)
	expiry := rec.StartedAt.Add(30 * 24 * time.Hour)
	rec.ExpiresAt = &expiry
	var input []service.RequestContentPart
	if withInput {
		input = turnFixtureText("积压的用户输入", "input", "")
	}
	id, err := repo.Begin(context.Background(), &rec, input)
	require.NoError(t, err)
	finishTurnFixture(t, repo, id, rec, "积压的回复")
	return id
}

// TestRequestTurnPostgresBacklogFreshRoot 验证明确的用户输入不受引用查找窗口限制，续轮和身份冲突仍各自隔离。
func TestRequestTurnPostgresBacklogFreshRoot(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	root := parentTurnFixtureRecord(401, "root", "backlog-thread", "backlog-turn")
	rootID := backlogTurnFixture(t, repo, root, true)
	first, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.Zero(t, first.AggregatedVersion)
	require.Positive(t, first.DataVersion)
	aggregateTurnFixture(t, repo)
	stored, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.NotNil(t, stored.TurnID)
	require.Equal(t, "linked", stored.AssociationState)
	require.Equal(t, stored.DataVersion, stored.AggregatedVersion)
	turn, err := repo.GetTurn(ctx, *stored.TurnID)
	require.NoError(t, err)
	require.Equal(t, &rootID, turn.InputRecordID)
	require.Equal(t, &rootID, turn.FinalRecordID)
	require.True(t, first.StartedAt.Equal(turn.StartedAt))
	require.NotNil(t, turn.ExpiresAt)
	require.True(t, first.ExpiresAt.Equal(*turn.ExpiresAt), "归组时间不能延长原始保留期")

	other := parentTurnFixtureRecord(401, "root", "backlog-thread", "backlog-turn")
	duplicateID := backlogTurnFixture(t, repo, other, true)
	continuation := turnFixtureRecord(401, "tool_continuation")
	continuation.CallRole = "continuation"
	continuation.PreviousResponseID = turnStringPointer("missing-response")
	childID := backlogTurnFixture(t, repo, continuation, false)
	aggregateTurnFixture(t, repo)
	duplicate, err := repo.Get(ctx, duplicateID)
	require.NoError(t, err)
	require.Nil(t, duplicate.TurnID)
	require.Equal(t, "conflict", duplicate.AssociationState)
	require.Equal(t, turnStringPointer("identity_input_conflict"), duplicate.AssociationReason)
	child, err := repo.Get(ctx, childID)
	require.NoError(t, err)
	require.Nil(t, child.TurnID)
	require.Equal(t, "unlinked", child.AssociationState)
	require.Equal(t, turnStringPointer("association_timeout"), child.AssociationReason)
	list, err := repo.ListTurns(ctx, service.RequestContentListFilter{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.EqualValues(t, 1, list.Total)
	require.Len(t, list.Items, 1)
	require.Equal(t, &rootID, list.Items[0].FinalRecordID)
	require.EqualValues(t, 1, list.Items[0].CallCount)
}

// TestRequestTurnPostgresBacklogSourceWindow 验证首次处理时只接受截止前出现的明确来源。
func TestRequestTurnPostgresBacklogSourceWindow(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	root := parentTurnFixtureRecord(405, "root", "old-thread", "old-turn")
	root.Links = []service.RequestRecordLink{{RefKind: "response", RefRole: "produced", RefNamespace: "client", RefValue: "old-reply"}}
	rootID := backlogTurnFixture(t, repo, root, true)
	require.NoError(t, repo.aggregateTurnRecord(ctx, rootID))
	linked, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.NotNil(t, linked.TurnID)

	child := turnFixtureRecord(405, "tool_continuation")
	child.CallRole = "continuation"
	child.Links = []service.RequestRecordLink{{RefKind: "response", RefRole: "consumed", RefNamespace: "client", RefValue: "old-reply"}}
	childID := backlogTurnFixture(t, repo, child, false)
	aux := parentTurnFixtureRecord(405, "auxiliary", "nested", "nested-first")
	aux.Links = []service.RequestRecordLink{parentTurnFixtureLink("old-thread", "old-turn")}
	auxID := backlogTurnFixture(t, repo, aux, true)
	aggregateTurnFixture(t, repo)
	for _, id := range []int64{childID, auxID} {
		record, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, linked.TurnID, record.TurnID)
		require.Equal(t, "linked", record.AssociationState)
	}

	// 新辅助来源已经归属同一旧提问，但它自身在消费方窗口关闭之后才出现。
	late := parentTurnFixtureRecord(405, "auxiliary", "nested", "nested-late")
	late.Links = []service.RequestRecordLink{parentTurnFixtureLink("old-thread", "old-turn")}
	lateID, err := repo.Begin(ctx, &late, turnFixtureText("晚到任务", "input", ""))
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, lateID))
	grandchild := parentTurnFixtureRecord(405, "auxiliary", "worker", "subtask")
	grandchild.Links = []service.RequestRecordLink{parentTurnFixtureLink("nested", "nested-late")}
	grandchildID := backlogTurnFixture(t, repo, grandchild, true)
	emptyRoot := parentTurnFixtureRecord(405, "root", "old-thread", "old-turn")
	emptyID := backlogTurnFixture(t, repo, emptyRoot, false)
	aggregateTurnFixture(t, repo)
	for _, id := range []int64{grandchildID, emptyID} {
		record, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Nil(t, record.TurnID)
		require.Equal(t, turnStringPointer("association_timeout"), record.AssociationReason)
	}
}

// TestRequestTurnPostgresBacklogExpiredConflict 验证旧冲突保留原因且不再无限领取过期引用。
func TestRequestTurnPostgresBacklogExpiredConflict(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	rec := parentTurnFixtureRecord(406, "auxiliary", "expired", "conflict")
	rec.AssociationState, rec.AssociationReason = "conflict", turnStringPointer("identity_conflict")
	rec.Links = []service.RequestRecordLink{parentTurnFixtureLink("old-thread", "old-turn")}
	id := backlogTurnFixture(t, repo, rec, true)
	done, err := repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Equal(t, 1, done)
	record, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "conflict", record.AssociationState)
	require.Equal(t, rec.AssociationReason, record.AssociationReason)
	var expired bool
	require.NoError(t, db.QueryRow(`SELECT relation_state='expired' AND retry_after IS NULL FROM request_record_links WHERE record_id=$1`, id).Scan(&expired))
	require.True(t, expired)
	done, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, done)
}

// TestRequestTurnPostgresBacklogMigration 验证升级只重排仍可见且有原始输入的超时主调用。
func TestRequestTurnPostgresBacklogMigration(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	cases := []struct {
		name  string
		role  string
		input bool
	}{
		{"active", "root", true},
		{"no_input", "root", false},
		{"auxiliary", "auxiliary", true},
		{"continuation", "continuation", false},
		{"expired", "root", true},
		{"deleted", "root", true},
		{"deleted_identity", "root", true},
		{"historical", "root", true},
		{"conflict", "root", true},
		{"link_limit", "root", true},
	}
	ids := make(map[string]int64, len(cases))
	for _, tc := range cases {
		rec := turnFixtureRecord(402, "captured")
		rec.CallRole = tc.role
		if tc.name == "deleted_identity" {
			rec.OriginalThreadID = turnStringPointer("deleted-thread")
			rec.OriginalTurnID = turnStringPointer("deleted-turn")
		}
		id := backlogTurnFixture(t, repo, rec, tc.input)
		ids[tc.name] = id
		// 还原旧版已提交的超时结果，避免依赖新代码还能触发同一缺陷。
		_, err := db.ExecContext(ctx, `UPDATE request_records SET
			association_state=CASE WHEN $2='conflict' THEN 'conflict' ELSE 'unlinked' END,
			association_reason=CASE WHEN $2='conflict' THEN 'identity_input_conflict' ELSE 'association_timeout' END,
			schema_version=CASE WHEN $2='historical' THEN 1 ELSE 2 END,
			capture_issue_code=CASE WHEN $2='link_limit' THEN 'link_limit' END,
			data_version=10, aggregated_version=10,
			retention_source=CASE WHEN $2='expired' THEN 'override' ELSE retention_source END,
			expires_at=CASE WHEN $2='expired' THEN NOW()-INTERVAL '1 second' ELSE expires_at END,
			deleted_at=CASE WHEN $2='deleted' THEN NOW() END,
			purge_after=CASE WHEN $2='deleted' THEN NOW()+INTERVAL '7 days' END
			WHERE id=$1`, id, tc.name)
		require.NoError(t, err)
	}
	// 已有删除标记的提问身份必须阻止尚未来得及清理的历史调用被迁移重新排队。
	_, err := db.ExecContext(ctx, `INSERT INTO request_turns(turn_uid,user_id,api_key_id,protocol,
		external_thread_id,external_turn_id,identity_source,started_at,last_event_at,deleted_at,purge_after)
		SELECT capture_id,user_id,api_key_id,protocol,original_thread_id,original_turn_id,
			'root_capture',started_at,started_at,NOW(),NOW()+INTERVAL '7 days' FROM request_records WHERE id=$1`, ids["deleted_identity"])
	require.NoError(t, err)
	body, err := migrations.FS.ReadFile("900010_custom_request_turn_backlog.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(body))
	require.NoError(t, err)
	for _, tc := range cases {
		var queued bool
		require.NoError(t, db.QueryRowContext(ctx, `SELECT data_version>aggregated_version AND aggregate_retry_after IS NULL
			FROM request_records WHERE id=$1`, ids[tc.name]).Scan(&queued))
		require.Equal(t, tc.name == "active", queued, tc.name)
	}
	aggregateTurnFixture(t, repo)
	list, err := repo.ListTurns(ctx, service.RequestContentListFilter{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.Len(t, list.Items, 1)
	rootID := ids["active"]
	turn := list.Items[0]
	require.Equal(t, &rootID, turn.RootRecordID)
	require.Equal(t, &rootID, turn.InputRecordID)
	require.Equal(t, &rootID, turn.FinalRecordID)
	require.Equal(t, "completed", turn.ExecutionState)
	for _, name := range []string{"expired", "deleted", "deleted_identity"} {
		_, err = repo.Get(ctx, ids[name])
		require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	}
	_, err = db.ExecContext(ctx, string(body))
	require.NoError(t, err)
	var queued int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM request_records WHERE data_version>aggregated_version`).Scan(&queued))
	require.Zero(t, queued, "重复执行不能让已恢复的根调用再次进入队列")
}

// TestRequestTurnPostgresBacklogPendingSummary 验证归组提交后进程退出，下一批即使无调用待办也会重建提问汇总。
func TestRequestTurnPostgresBacklogPendingSummary(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	root, rootID, turn := parentTurnFixtureRoot(t, repo, 404, "resume-thread", "resume-turn")
	child := turnFixtureRecord(404, "tool_continuation")
	child.OriginalThreadID, child.OriginalTurnID = root.OriginalThreadID, root.OriginalTurnID
	child.CallRole = "continuation"
	childID, err := repo.Begin(ctx, &child, nil)
	require.NoError(t, err)
	finishTurnFixture(t, repo, childID, child, "续轮的最终回复")
	require.NoError(t, repo.associateTurnRecord(ctx, childID))
	pending, err := repo.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	require.Nil(t, pending.FinalRecordID, "汇总重建前不能沿用旧的单次回复")
	require.Equal(t, "in_progress", pending.ExecutionState)
	require.Greater(t, pending.AggregateVersion, turn.AggregateVersion)

	restored := &requestContentRepository{db: db}
	done, err := restored.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, done, "重启后只应补做提问汇总")
	after, err := restored.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	require.Equal(t, &rootID, after.InputRecordID)
	require.Equal(t, &childID, after.FinalRecordID)
	require.Equal(t, "completed", after.ExecutionState)
	require.EqualValues(t, 2, after.CallCount)
	require.Greater(t, after.AggregateVersion, pending.AggregateVersion)
	var cleared bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT recompute_pending_at IS NULL FROM request_turns WHERE id=$1`, turn.ID).Scan(&cleared))
	require.True(t, cleared)
}

// TestRequestTurnPostgresBacklogLargeTurnBatch 使用六千余次辅助工具调用，验证同批合并、计数和主回复隔离。
func TestRequestTurnPostgresBacklogLargeTurnBatch(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 403, "long-thread", "long-turn")
	const previous = 6200
	// 直接构造历史关联事实，避免准备数据时逐次重算整个提问。
	_, err := db.ExecContext(ctx, `WITH calls AS (
		INSERT INTO request_records(capture_id,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,
			transport,stream,started_at,completed_at,request_state,capture_state,expires_at,
			schema_version,association_state,call_role,turn_id,data_version,aggregated_version)
		SELECT md5('long-turn-'||n::text)::uuid,user_id,api_key_id,user_name,api_key_name,protocol,endpoint,
			transport,stream,started_at,completed_at,'completed','complete',expires_at,
			2,'linked','auxiliary',turn_id,2,2
		FROM request_records CROSS JOIN generate_series(1,$2::integer) n WHERE id=$1
		RETURNING id,user_id,api_key_id,protocol,started_at
	)
	INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,
		ref_namespace,ref_value,scope_kind,scope_value,relation_state,resolve_deadline)
	SELECT id,user_id,api_key_id,protocol,'tool_call','produced',
		'client','past-tool-'||id::text,'thread','long-thread','resolved',started_at+INTERVAL '24 hours'
	FROM calls`, rootID, previous)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE request_turns SET call_count=$2::bigint+1,tool_call_count=$2 WHERE id=$1`, turn.ID, previous)
	require.NoError(t, err)
	const additions = 8
	for i := range additions {
		aux := parentTurnFixtureRecord(403, "auxiliary", fmt.Sprintf("worker-%d", i), "child")
		aux.Links = []service.RequestRecordLink{
			parentTurnFixtureLink("long-thread", "long-turn"),
			{RefKind: "tool_call", RefRole: "produced", RefNamespace: "client", RefValue: fmt.Sprintf("new-tool-%d", i),
				ScopeKind: turnStringPointer("thread"), ScopeValue: aux.OriginalThreadID},
		}
		id, err := repo.Begin(ctx, &aux, turnFixtureText("辅助任务", "input", ""))
		require.NoError(t, err)
		finishTurnFixture(t, repo, id, aux, "辅助回复")
	}
	done, err := repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Equal(t, additions, done)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 1+previous+additions, previous+additions)
	after, err := repo.GetTurn(ctx, turn.ID)
	require.NoError(t, err)
	require.Greater(t, after.AggregateVersion, turn.AggregateVersion)
	require.Less(t, after.AggregateVersion-turn.AggregateVersion, int64(additions), "同一提问不应为每条辅助调用各重算一次")
	done, err = repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, done)
}
