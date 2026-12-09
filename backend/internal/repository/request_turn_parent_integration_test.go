package repository

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

// parentTurnFixtureLink 构造完整的父线程和父轮次引用，不依赖不同代理共享线程标识。
func parentTurnFixtureLink(thread, turn string) service.RequestRecordLink {
	return service.RequestRecordLink{
		RefKind: "parent_turn", RefRole: "consumed", RefNamespace: "client", RefValue: turn,
		ScopeKind: turnStringPointer("thread"), ScopeValue: turnStringPointer(thread),
	}
}

// parentTurnFixtureRecord 创建带独立消息身份的合成请求，辅助调用同样包含已采集的任务输入。
func parentTurnFixtureRecord(userID int64, role, thread, turn string) service.RequestRecord {
	rec := turnFixtureRecord(userID, "captured")
	rec.CallRole = role
	rec.OriginalThreadID, rec.OriginalTurnID = turnStringPointer(thread), turnStringPointer(turn)
	rec.ClientMessageID = turnStringPointer("message-" + rec.CaptureID)
	return rec
}

// parentTurnFixtureRoot 创建只有单响应证据的主提问，便于发现辅助工具或未结束调用误阻塞完成的回归。
func parentTurnFixtureRoot(t *testing.T, repo *requestContentRepository, userID int64, thread, turn string) (service.RequestRecord, int64, *service.RequestTurn) {
	t.Helper()
	ctx := context.Background()
	rec := parentTurnFixtureRecord(userID, "root", thread, turn)
	id, err := repo.Begin(ctx, &rec, turnFixtureText("主提问输入", "input", ""))
	require.NoError(t, err)
	completed, duration := rec.StartedAt.Add(time.Second), int64(1000)
	rec.RequestState, rec.CaptureState, rec.DeliveryState = "completed", "complete", "written"
	rec.CompletedAt, rec.DurationMS = &completed, &duration
	rec.CompletionEvidence = "single_response"
	rec.ObservedPhases = []string{"unclassified"}
	rec.Metadata["output_state"] = "captured"
	require.NoError(t, repo.Finish(ctx, id, &rec, turnFixtureText("主提问最终回复", "output", "unclassified")))
	require.NoError(t, repo.aggregateTurnRecord(ctx, id))
	stored, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, stored.TurnID)
	created, err := repo.GetTurn(ctx, *stored.TurnID)
	require.NoError(t, err)
	require.Equal(t, "completed", created.ExecutionState)
	require.Equal(t, "single_response", created.CompletionEvidence)
	return rec, id, created
}

// assertParentTurnPrimary 验证提问列表和详情始终读取主输入及主回复，辅助正文不得成为展示来源。
func assertParentTurnPrimary(t *testing.T, repo *requestContentRepository, turnID, rootID, callCount, toolCount int64) {
	t.Helper()
	ctx := context.Background()
	turn, err := repo.GetTurn(ctx, turnID)
	require.NoError(t, err)
	require.Equal(t, "completed", turn.ExecutionState)
	require.Equal(t, "complete", turn.CaptureState)
	require.Equal(t, "single_response", turn.CompletionEvidence)
	require.Nil(t, turn.IssueCode)
	require.NotNil(t, turn.RootRecordID)
	require.NotNil(t, turn.InputRecordID)
	require.NotNil(t, turn.FinalRecordID)
	require.Equal(t, rootID, *turn.RootRecordID)
	require.Equal(t, rootID, *turn.InputRecordID)
	require.Equal(t, rootID, *turn.FinalRecordID)
	require.Equal(t, callCount, turn.CallCount)
	require.Equal(t, toolCount, turn.ToolCallCount)
	detail, err := repo.TurnDetail(ctx, turnID)
	require.NoError(t, err)
	require.NotNil(t, detail.Input)
	require.NotNil(t, detail.FinalOutput)
	require.Equal(t, rootID, detail.Input.RecordID)
	require.Equal(t, rootID, detail.FinalOutput.RecordID)
	require.Len(t, detail.Input.Page.Items, 1)
	require.Len(t, detail.FinalOutput.Page.Items, 1)
	require.Equal(t, "主提问输入", *detail.Input.Page.Items[0].TextContent)
	require.Equal(t, "主提问最终回复", *detail.FinalOutput.Page.Items[0].TextContent)
}

// TestRequestTurnPostgresParentAuxiliaryCaptured 验证带任务输入、待查工具及未结束状态的辅助调用只归组，不改变主回复。
func TestRequestTurnPostgresParentAuxiliaryCaptured(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 301, "root-thread", "root-turn")
	aux := parentTurnFixtureRecord(301, "auxiliary", "agent-thread", "agent-turn")
	aux.Links = []service.RequestRecordLink{
		parentTurnFixtureLink("root-thread", "root-turn"),
		{RefKind: "tool_call", RefRole: "consumed", RefNamespace: "client", RefValue: "missing-tool",
			ScopeKind: turnStringPointer("thread"), ScopeValue: aux.OriginalThreadID},
		{RefKind: "tool_call", RefRole: "produced", RefNamespace: "client", RefValue: "agent-tool",
			ScopeKind: turnStringPointer("thread"), ScopeValue: aux.OriginalThreadID},
	}
	auxID, err := repo.Begin(ctx, &aux, turnFixtureText("子代理自己的任务输入", "input", ""))
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, auxID))
	stored, err := repo.Get(ctx, auxID)
	require.NoError(t, err)
	require.Equal(t, "linked", stored.AssociationState)
	require.Equal(t, "in_progress", stored.RequestState)
	require.Equal(t, "captured", stored.Metadata["input_state"])
	require.NotNil(t, stored.TurnID)
	require.Equal(t, turn.ID, *stored.TurnID)
	var pending int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM request_record_links WHERE record_id=$1 AND ref_kind='tool_call' AND ref_role='consumed' AND relation_state='pending'`, auxID).Scan(&pending))
	require.Equal(t, 1, pending, "辅助工具来源仍应保留待查状态")
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 1)

	finishTurnFixture(t, repo, auxID, aux, "子代理声称完成的回复")
	require.NoError(t, repo.aggregateTurnRecord(ctx, auxID))
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 1)
	_, err = repo.TurnContents(ctx, turn.ID, "output", auxID, "")
	require.ErrorIs(t, err, service.ErrRequestContentNotFound)
	list, err := repo.ListTurns(ctx, service.RequestContentListFilter{Page: 1, PageSize: 20})
	require.NoError(t, err)
	require.EqualValues(t, 1, list.Total, "辅助任务输入不能创建第二条提问")
}

// TestRequestTurnPostgresParentIdentityIsolation 验证父引用必须同时满足用户、密钥、协议和完整父作用域。
func TestRequestTurnPostgresParentIdentityIsolation(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 311, "root-thread", "root-turn")
	cases := []struct {
		name       string
		userID     int64
		apiKeyID   int64
		protocol   string
		namespace  string
		scopeKind  *string
		scopeValue *string
		parentTurn string
		wantState  string
		wantReason string
	}{
		{"different_user", 312, 311, "responses", "client", turnStringPointer("thread"), turnStringPointer("root-thread"), "root-turn", "pending", "waiting_source"},
		{"different_api_key", 311, 312, "responses", "client", turnStringPointer("thread"), turnStringPointer("root-thread"), "root-turn", "pending", "waiting_source"},
		{"different_protocol", 311, 311, "chat_completions", "client", turnStringPointer("thread"), turnStringPointer("root-thread"), "root-turn", "pending", "waiting_source"},
		{"different_parent_thread", 311, 311, "responses", "client", turnStringPointer("thread"), turnStringPointer("other-thread"), "root-turn", "pending", "waiting_source"},
		{"different_parent_turn", 311, 311, "responses", "client", turnStringPointer("thread"), turnStringPointer("root-thread"), "other-turn", "pending", "waiting_source"},
		{"different_namespace", 311, 311, "responses", "upstream", turnStringPointer("thread"), turnStringPointer("root-thread"), "root-turn", "conflict", "scope_missing"},
		{"missing_scope", 311, 311, "responses", "client", nil, nil, "root-turn", "conflict", "scope_missing"},
		{"different_scope_kind", 311, 311, "responses", "client", turnStringPointer("response"), turnStringPointer("root-thread"), "root-turn", "conflict", "scope_missing"},
		{"empty_scope_kind", 311, 311, "responses", "client", turnStringPointer(""), turnStringPointer("root-thread"), "root-turn", "conflict", "scope_missing"},
		{"empty_scope_value", 311, 311, "responses", "client", turnStringPointer("thread"), turnStringPointer(""), "root-turn", "conflict", "scope_missing"},
	}
	isolatedIDs := make(map[string]int64, len(cases))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aux := parentTurnFixtureRecord(tc.userID, "auxiliary", "agent-"+tc.name, "agent-turn")
			aux.APIKeyID, aux.Protocol = tc.apiKeyID, tc.protocol
			aux.Links = []service.RequestRecordLink{{RefKind: "parent_turn", RefRole: "consumed",
				RefNamespace: tc.namespace, RefValue: tc.parentTurn, ScopeKind: tc.scopeKind, ScopeValue: tc.scopeValue}}
			id, err := repo.Begin(ctx, &aux, turnFixtureText("隔离任务输入", "input", ""))
			require.NoError(t, err)
			require.NoError(t, repo.aggregateTurnRecord(ctx, id))
			stored, err := repo.Get(ctx, id)
			require.NoError(t, err)
			require.Nil(t, stored.TurnID)
			require.Equal(t, tc.wantState, stored.AssociationState)
			require.NotNil(t, stored.AssociationReason)
			require.Equal(t, tc.wantReason, *stored.AssociationReason)
			isolatedIDs[tc.name] = id
		})
	}
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 1, 0)
	require.NoError(t, repo.DeleteTurn(ctx, turn.ID))
	for _, tc := range cases {
		t.Run(tc.name+"_after_foreign_parent_delete", func(t *testing.T) {
			_, err := repo.Get(ctx, isolatedIDs[tc.name])
			require.NoError(t, err, "不完整或不同鉴权范围的父身份不能导致其他调用被删除遮蔽")
			late := parentTurnFixtureRecord(tc.userID, "auxiliary", "late-"+tc.name, "late-turn")
			late.APIKeyID, late.Protocol = tc.apiKeyID, tc.protocol
			late.Links = []service.RequestRecordLink{{RefKind: "parent_turn", RefRole: "consumed",
				RefNamespace: tc.namespace, RefValue: tc.parentTurn, ScopeKind: tc.scopeKind, ScopeValue: tc.scopeValue}}
			_, err = repo.Begin(ctx, &late, turnFixtureText("其他作用域的合法迟到输入", "input", ""))
			require.NoError(t, err)
		})
	}
}

// TestRequestTurnPostgresParentNestedAuxiliary 验证孙代理通过父代理的独立线程和轮次归到同一主提问。
func TestRequestTurnPostgresParentNestedAuxiliary(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 321, "root-thread", "root-turn")
	child := parentTurnFixtureRecord(321, "auxiliary", "child-thread", "child-turn")
	child.Links = []service.RequestRecordLink{parentTurnFixtureLink("root-thread", "root-turn")}
	childID, err := repo.Begin(ctx, &child, turnFixtureText("子代理任务", "input", ""))
	require.NoError(t, err)
	grandchild := parentTurnFixtureRecord(321, "auxiliary", "grandchild-thread", "grandchild-turn")
	grandchild.Links = []service.RequestRecordLink{parentTurnFixtureLink("child-thread", "child-turn")}
	grandchildID, err := repo.Begin(ctx, &grandchild, turnFixtureText("孙代理任务", "input", ""))
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, grandchildID))
	waiting, err := repo.Get(ctx, grandchildID)
	require.NoError(t, err)
	require.Nil(t, waiting.TurnID)
	require.Equal(t, "pending", waiting.AssociationState)
	// 让退避远离当前时间，只有父调用首次归组的身份唤醒才能使孙代理进入下一批。
	_, err = db.ExecContext(ctx, `UPDATE request_record_links SET retry_after=NOW()+INTERVAL '1 hour' WHERE record_id=$1`, grandchildID)
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, childID))
	var ready bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT retry_after<=NOW() FROM request_record_links WHERE record_id=$1 AND ref_kind='parent_turn'`, grandchildID).Scan(&ready))
	require.True(t, ready, "已归组的辅助父调用应立即唤醒其原始身份的消费者")
	aggregateTurnFixture(t, repo)
	for _, id := range []int64{childID, grandchildID} {
		stored, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "linked", stored.AssociationState)
		require.NotNil(t, stored.TurnID)
		require.Equal(t, turn.ID, *stored.TurnID)
	}
	var resolvedParent int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT target_record_id FROM request_record_links WHERE record_id=$1 AND ref_kind='parent_turn' AND relation_state='resolved'`, grandchildID).Scan(&resolvedParent))
	require.Equal(t, childID, resolvedParent)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 3, 0)
}

// TestRequestTurnPostgresParentDeletedQueuedAuxiliary 验证直接或嵌套父提问删除立即遮蔽排队正文，并拒绝迟到写入。
func TestRequestTurnPostgresParentDeletedQueuedAuxiliary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		nested bool
		linked bool
	}{
		{"direct_parent", false, false},
		{"linked_parent", true, true},
		{"queued_parent", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			_, _, turn := parentTurnFixtureRoot(t, repo, 331, "root-thread", "root-turn")
			parentThread, parentTurn := "root-thread", "root-turn"
			if tc.nested {
				child := parentTurnFixtureRecord(331, "auxiliary", "child-thread", "child-turn")
				child.Links = []service.RequestRecordLink{parentTurnFixtureLink(parentThread, parentTurn)}
				childID, err := repo.Begin(ctx, &child, turnFixtureText("已归组父代理任务", "input", ""))
				require.NoError(t, err)
				if tc.linked {
					require.NoError(t, repo.aggregateTurnRecord(ctx, childID))
				}
				parentThread, parentTurn = "child-thread", "child-turn"
			}
			queued := parentTurnFixtureRecord(331, "auxiliary", "queued-thread", "queued-turn")
			queued.Links = []service.RequestRecordLink{parentTurnFixtureLink(parentThread, parentTurn)}
			queuedID, err := repo.Begin(ctx, &queued, turnFixtureText("删除前已排队的辅助输入", "input", ""))
			require.NoError(t, err)
			finishTurnFixture(t, repo, queuedID, queued, "删除前已采集的辅助输出")
			queuedBefore, err := repo.Get(ctx, queuedID)
			require.NoError(t, err)
			require.Nil(t, queuedBefore.TurnID)
			require.NoError(t, repo.DeleteTurn(ctx, turn.ID))

			_, err = repo.Get(ctx, queuedID)
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			for _, direction := range []string{"input", "output"} {
				_, err = repo.Contents(ctx, queuedID, direction, "")
				require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			}
			list, err := repo.List(ctx, service.RequestContentListFilter{Page: 1, PageSize: 20})
			require.NoError(t, err)
			require.Empty(t, list.Items)
			var parts int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM request_record_contents WHERE record_id=$1`, queuedID).Scan(&parts))
			require.Equal(t, 2, parts, "尚未运行清理时仍通过父身份阻止读取")
			require.ErrorIs(t, repo.Finish(ctx, queuedID, &queued, nil), service.ErrRequestContentNotFound)
			late := parentTurnFixtureRecord(331, "auxiliary", "late-thread", "late-turn")
			late.Links = []service.RequestRecordLink{parentTurnFixtureLink(parentThread, parentTurn)}
			_, err = repo.Begin(ctx, &late, turnFixtureText("不允许写入的迟到任务", "input", ""))
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)

			cleaned, err := repo.Cleanup(ctx, 500)
			require.NoError(t, err)
			require.GreaterOrEqual(t, cleaned, int64(1))
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM request_record_contents WHERE record_id=$1`, queuedID).Scan(&parts))
			require.Zero(t, parts)
			var deleted bool
			require.NoError(t, db.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL FROM request_records WHERE id=$1`, queuedID).Scan(&deleted))
			require.True(t, deleted)
			_, err = repo.Begin(ctx, &late, turnFixtureText("清理后仍不能复活", "input", ""))
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
		})
	}
}

// TestRequestTurnPostgresParentInvalidChainVisibility 验证循环和超过32层的父链均不可读，恰好32层仍可正常读取。
func TestRequestTurnPostgresParentInvalidChainVisibility(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		cycle bool
	}{
		{"cycle", 2, true},
		{"over_depth", 34, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			ids := make([]int64, tc.count)
			for i := range ids {
				rec := parentTurnFixtureRecord(336, "auxiliary", fmt.Sprintf("chain-thread-%d", i), "chain-turn")
				id, err := repo.Begin(ctx, &rec, turnFixtureText("受父链保护的合成输入", "input", ""))
				require.NoError(t, err)
				ids[i] = id
			}
			// 直接构造旧记录的异常关系；正常 Begin 已拒绝将新正文挂入无法确认的父链。
			for i, id := range ids {
				if i+1 == len(ids) && !tc.cycle {
					break
				}
				next := (i + 1) % len(ids)
				_, err := db.ExecContext(ctx, `INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,scope_kind,scope_value,resolve_deadline) SELECT id,user_id,api_key_id,protocol,'parent_turn','consumed','client','chain-turn','thread',$2,NOW()+INTERVAL '24 hours' FROM request_records WHERE id=$1`, id, fmt.Sprintf("chain-thread-%d", next))
				require.NoError(t, err)
			}
			_, err := repo.Get(ctx, ids[0])
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			_, err = repo.Contents(ctx, ids[0], "input", "")
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			if tc.cycle {
				_, err = repo.Get(ctx, ids[1])
				require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			} else {
				_, err = repo.Get(ctx, ids[1])
				require.NoError(t, err, "32条父边的完整链不应被误判为超过限制")
			}
			late := parentTurnFixtureRecord(336, "auxiliary", "late-chain-thread", "late-chain-turn")
			late.Links = []service.RequestRecordLink{parentTurnFixtureLink("chain-thread-0", "chain-turn")}
			_, err = repo.Begin(ctx, &late, turnFixtureText("不能挂入异常父链的新正文", "input", ""))
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			cleaned, err := repo.Cleanup(ctx, 500)
			require.NoError(t, err)
			require.Zero(t, cleaned, "无法确认关联不等于已删除，不能据此清理正文")
			var retained int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM request_record_contents`).Scan(&retained))
			require.Equal(t, len(ids), retained)
		})
	}
}

// TestRequestTurnPostgresParentSharedIdentityInput 验证压缩辅助调用可保留历史输入，主调用的不同消息身份仍被判为冲突。
func TestRequestTurnPostgresParentSharedIdentityInput(t *testing.T) {
	repo, _ := turnIntegrationRepo(t)
	ctx := context.Background()
	root, rootID, turn := parentTurnFixtureRoot(t, repo, 341, "shared-thread", "shared-turn")
	aux := parentTurnFixtureRecord(341, "auxiliary", "shared-thread", "shared-turn")
	require.NotEqual(t, *root.ClientMessageID, *aux.ClientMessageID)
	auxID, err := repo.Begin(ctx, &aux, turnFixtureText("压缩调用携带的历史输入", "input", ""))
	require.NoError(t, err)
	finishTurnFixture(t, repo, auxID, aux, "压缩摘要不属于主回复")
	require.NoError(t, repo.aggregateTurnRecord(ctx, auxID))
	stored, err := repo.Get(ctx, auxID)
	require.NoError(t, err)
	require.Equal(t, "linked", stored.AssociationState)
	require.Nil(t, stored.AssociationReason)
	require.NotNil(t, stored.TurnID)
	require.Equal(t, turn.ID, *stored.TurnID)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 0)

	other := parentTurnFixtureRecord(341, "root", "shared-thread", "shared-turn")
	require.NotEqual(t, *root.ClientMessageID, *other.ClientMessageID)
	otherID, err := repo.Begin(ctx, &other, turnFixtureText("不同消息的新主输入", "input", ""))
	require.NoError(t, err)
	require.NoError(t, repo.aggregateTurnRecord(ctx, otherID))
	conflict, err := repo.Get(ctx, otherID)
	require.NoError(t, err)
	require.Nil(t, conflict.TurnID)
	require.Equal(t, "conflict", conflict.AssociationState)
	require.NotNil(t, conflict.AssociationReason)
	require.Equal(t, "identity_input_conflict", *conflict.AssociationReason)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 0)
}

// TestRequestTurnPostgresParentMigrationRequeuesAuxiliary 验证升级只重排队存活的辅助输入误判记录，不放宽主调用冲突或复活删除数据。
func TestRequestTurnPostgresParentMigrationRequeuesAuxiliary(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	_, rootID, turn := parentTurnFixtureRoot(t, repo, 351, "shared-thread", "shared-turn")
	cases := []struct {
		name   string
		role   string
		reason string
	}{
		{"active_auxiliary", "auxiliary", "identity_input_conflict"},
		{"main_conflict", "root", "identity_input_conflict"},
		{"expired_auxiliary", "auxiliary", "identity_input_conflict"},
		{"deleted_auxiliary", "auxiliary", "identity_input_conflict"},
		{"other_auxiliary_conflict", "auxiliary", "identity_conflict"},
	}
	ids := make(map[string]int64, len(cases))
	for _, tc := range cases {
		rec := parentTurnFixtureRecord(351, tc.role, "shared-thread", "shared-turn")
		id, err := repo.Begin(ctx, &rec, turnFixtureText("升级前的合成输入", "input", ""))
		require.NoError(t, err)
		finishTurnFixture(t, repo, id, rec, "升级前的合成输出")
		// 直接重建旧版本持久化结果，使迁移回归不依赖现有实现仍然产生旧缺陷。
		_, err = db.ExecContext(ctx, `UPDATE request_records SET association_state='conflict',association_reason=$2,data_version=10,aggregated_version=10,aggregate_retry_after=NOW()+INTERVAL '1 hour' WHERE id=$1`, id, tc.reason)
		require.NoError(t, err)
		ids[tc.name] = id
	}
	_, err := db.ExecContext(ctx, `UPDATE request_records SET retention_source='override',expires_at=NOW()-INTERVAL '1 second' WHERE id=$1`, ids["expired_auxiliary"])
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE request_records SET deleted_at=NOW(),purge_after=NOW()+INTERVAL '7 days' WHERE id=$1`, ids["deleted_auxiliary"])
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DROP INDEX idx_request_records_fresh_ready; DROP INDEX idx_request_records_retry_ready`)
	require.NoError(t, err)
	body, err := migrations.FS.ReadFile("900008_custom_request_turn_reliability.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(body))
	require.NoError(t, err)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var version, aggregated int64
			var retry sql.NullTime
			var state, reason string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT data_version,aggregated_version,aggregate_retry_after,association_state,association_reason FROM request_records WHERE id=$1`, ids[tc.name]).Scan(&version, &aggregated, &retry, &state, &reason))
			require.Equal(t, int64(10), aggregated)
			require.Equal(t, "conflict", state)
			require.Equal(t, tc.reason, reason)
			if tc.name == "active_auxiliary" {
				require.Equal(t, int64(11), version)
				require.False(t, retry.Valid)
			} else {
				require.Equal(t, int64(10), version)
				require.True(t, retry.Valid)
			}
		})
	}
	activeID := ids["active_auxiliary"]
	require.NoError(t, repo.aggregateTurnRecord(ctx, activeID))
	active, err := repo.Get(ctx, activeID)
	require.NoError(t, err)
	require.Equal(t, "linked", active.AssociationState)
	require.Nil(t, active.AssociationReason)
	require.NotNil(t, active.TurnID)
	require.Equal(t, turn.ID, *active.TurnID)
	main, err := repo.Get(ctx, ids["main_conflict"])
	require.NoError(t, err)
	require.Nil(t, main.TurnID)
	require.Equal(t, "conflict", main.AssociationState)
	require.Equal(t, "identity_input_conflict", *main.AssociationReason)
	assertParentTurnPrimary(t, repo, turn.ID, rootID, 2, 0)
}
