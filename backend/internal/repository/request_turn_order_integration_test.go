package repository

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// orderTurnRoot 只提供响应标识，避免测试中的续轮借用线程或消息身份归组。
func orderTurnRoot(user int64, response string) service.RequestRecord {
	root := turnFixtureRecord(user, "captured")
	root.ClientResponseID = turnStringPointer(response)
	return root
}

// orderTurnReply 仅提供前序响应标识，确保最终回复必须经由正确的前序调用归组。
func orderTurnReply(user int64, response string) service.RequestRecord {
	reply := turnFixtureRecord(user, "tool_continuation")
	reply.CallRole = "continuation"
	reply.PreviousResponseID = turnStringPointer(response)
	return reply
}

// advanceOrderRetry 只提前已有的退避，不补建待办，也不改动实际关联截止时间。
func advanceOrderRetry(t *testing.T, db *sql.DB, id int64) {
	t.Helper()
	_, err := db.Exec(`UPDATE request_record_links SET retry_after=NOW() WHERE record_id=$1 AND retry_after>NOW()`, id)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NOW() WHERE id=$1 AND aggregate_retry_after>NOW()`, id)
	require.NoError(t, err)
}

// crossOrderWindow 先在第 23 小时正常登记来源，再将隔离用例的时钟推进两小时，保留原有关联证据。
func crossOrderWindow(t *testing.T, repo *requestContentRepository, reply service.RequestRecord, sources ...int64) int64 {
	t.Helper()
	ctx := context.Background()
	reply.StartedAt = reply.StartedAt.Add(3 * time.Hour)
	id := backlogTurnFixture(t, repo, reply, false)
	require.NoError(t, repo.associateTurnRecord(ctx, id))
	before, err := repo.Get(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "pending", before.AssociationState)
	require.Equal(t, turnStringPointer("waiting_source"), before.AssociationReason)
	require.Positive(t, before.AggregatedVersion)
	var registered []int64
	rows, err := repo.db.Query(`SELECT COALESCE(target_record_id,0) FROM request_record_links
		WHERE record_id=$1 AND ref_role='consumed' AND resolve_deadline>NOW() ORDER BY ref_value`, id)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var target int64
		require.NoError(t, rows.Scan(&target))
		registered = append(registered, target)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, sources, registered)
	_, err = repo.db.Exec(`UPDATE request_records SET started_at=started_at-INTERVAL '2 hours',
		completed_at=completed_at-INTERVAL '2 hours',expires_at=expires_at-INTERVAL '2 hours',
		created_at=created_at-INTERVAL '2 hours',updated_at=updated_at-INTERVAL '2 hours'`)
	require.NoError(t, err)
	_, err = repo.db.Exec(`UPDATE request_record_links SET resolve_deadline=resolve_deadline-INTERVAL '2 hours',
		retry_after=retry_after-INTERVAL '2 hours',created_at=created_at-INTERVAL '2 hours',updated_at=updated_at-INTERVAL '2 hours'`)
	require.NoError(t, err)
	return id
}

// TestRequestTurnPostgresOrderCrossWindowReply 验证截止前登记的唯一来源既可立即关联，也可跨窗等待归组后唤醒。
func TestRequestTurnPostgresOrderCrossWindowReply(t *testing.T) {
	for _, name := range []string{"ready", "queued"} {
		t.Run(name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			rootID := backlogTurnFixture(t, repo, orderTurnRoot(708, "source"), true)
			replyID := crossOrderWindow(t, repo, orderTurnReply(708, "source"), rootID)
			if name == "queued" {
				require.NoError(t, repo.associateTurnRecord(ctx, replyID))
				waiting, err := repo.Get(ctx, replyID)
				require.NoError(t, err)
				require.Equal(t, "pending", waiting.AssociationState)
				require.Nil(t, waiting.TurnID)
			}
			require.NoError(t, repo.associateTurnRecord(ctx, rootID))
			repo = &requestContentRepository{db: db}
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			reply, err := repo.Get(ctx, replyID)
			require.NoError(t, err)
			require.Equal(t, root.TurnID, reply.TurnID)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			require.Equal(t, &replyID, turn.FinalRecordID)
			var deadline time.Time
			require.NoError(t, db.QueryRow(`SELECT resolve_deadline FROM request_record_links WHERE record_id=$1 AND ref_role='consumed'`, replyID).Scan(&deadline))
			require.True(t, reply.StartedAt.Add(24*time.Hour).Equal(deadline))
		})
	}
}

// TestRequestTurnPostgresOrderIdentity 验证只携带完整轮次身份的续轮可以先于根调用处理。
func TestRequestTurnPostgresOrderIdentity(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	root := parentTurnFixtureRecord(702, "root", "thread", "turn")
	root.StartedAt = root.StartedAt.Add(-26 * time.Hour)
	root.ExpiresAt, root.DefaultRetentionDays = nil, nil
	rootID, err := repo.Begin(ctx, &root, turnFixtureText("先落库的提问", "input", ""))
	require.NoError(t, err)
	finishTurnFixture(t, repo, rootID, root, "")
	child := turnFixtureRecord(702, "tool_continuation")
	child.CallRole = "continuation"
	child.OriginalThreadID, child.OriginalTurnID = root.OriginalThreadID, root.OriginalTurnID
	childID := backlogTurnFixture(t, repo, child, false)
	require.NoError(t, repo.associateTurnRecord(ctx, childID))
	repo = &requestContentRepository{db: db}
	aggregateTurnFixture(t, repo)
	rootAfter, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.NotNil(t, rootAfter.TurnID)
	link, err := repo.Get(ctx, childID)
	require.NoError(t, err)
	require.Equal(t, rootAfter.TurnID, link.TurnID)
	turn, err := repo.GetTurn(ctx, *rootAfter.TurnID)
	require.NoError(t, err)
	require.Equal(t, &childID, turn.FinalRecordID)
	require.EqualValues(t, 2, turn.CallCount)
}

// TestRequestTurnPostgresOrderNestedParent 验证孙调用、子调用、主调用逆序归组，不允许辅助回复替换主回复。
func TestRequestTurnPostgresOrderNestedParent(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	root := parentTurnFixtureRecord(703, "root", "main", "first")
	rootID := backlogTurnFixture(t, repo, root, true)
	agent := parentTurnFixtureRecord(703, "auxiliary", "agent", "second")
	agent.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first")}
	agentID := backlogTurnFixture(t, repo, agent, true)
	worker := parentTurnFixtureRecord(703, "auxiliary", "worker", "third")
	worker.Links = []service.RequestRecordLink{parentTurnFixtureLink("agent", "second")}
	workerID := backlogTurnFixture(t, repo, worker, true)
	require.NoError(t, repo.associateTurnRecord(ctx, workerID))
	require.NoError(t, repo.associateTurnRecord(ctx, agentID))
	repo = &requestContentRepository{db: db}
	aggregateTurnFixture(t, repo)
	linked, err := repo.Get(ctx, rootID)
	require.NoError(t, err)
	require.NotNil(t, linked.TurnID)
	for _, id := range []int64{agentID, workerID} {
		rec, err := repo.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, linked.TurnID, rec.TurnID)
		require.Equal(t, "linked", rec.AssociationState)
	}
	turn, err := repo.GetTurn(ctx, *linked.TurnID)
	require.NoError(t, err)
	require.Equal(t, &rootID, turn.InputRecordID)
	require.Equal(t, &rootID, turn.FinalRecordID)
	require.EqualValues(t, 3, turn.CallCount)
}

// TestRequestTurnPostgresOrderAmbiguousParent 验证跨窗后同名父代理按不同顺序处理，
// 只有实际归入同一提问时，子代理与消费其回复的主续轮才能一同关联。
func TestRequestTurnPostgresOrderAmbiguousParent(t *testing.T) {
	for _, tc := range []struct {
		name, secondParent string
		workerFirst        bool
	}{
		{"parents_first", "second", false},
		{"child_first", "second", true},
		{"same_turn", "first", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 708
			var roots, parents []int64
			for _, step := range []string{"first", "second"} {
				root := parentTurnFixtureRecord(user, "root", "main", step)
				id := backlogTurnFixture(t, repo, root, true)
				require.NoError(t, repo.associateTurnRecord(ctx, id))
				roots = append(roots, id)
			}
			for _, step := range []string{"first", tc.secondParent} {
				parent := parentTurnFixtureRecord(user, "auxiliary", "nested", "task")
				parent.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", step)}
				parents = append(parents, backlogTurnFixture(t, repo, parent, true))
			}
			worker := parentTurnFixtureRecord(user, "auxiliary", "worker", "step")
			worker.Links = []service.RequestRecordLink{parentTurnFixtureLink("nested", "task")}
			worker.ClientResponseID = turnStringPointer("result")
			workerID := backlogTurnFixture(t, repo, worker, true)
			reply := orderTurnReply(user, "result")
			reply.OriginalThreadID = worker.OriginalThreadID
			replyID := backlogTurnFixture(t, repo, reply, false)

			require.NoError(t, repo.associateTurnRecord(ctx, parents[0]))
			if tc.workerFirst {
				require.NoError(t, repo.associateTurnRecord(ctx, workerID))
				waiting, err := repo.Get(ctx, workerID)
				require.NoError(t, err)
				require.Nil(t, waiting.TurnID)
				require.Equal(t, turnStringPointer(waitingAggregation), waiting.AssociationReason)
				require.NoError(t, repo.associateTurnRecord(ctx, replyID))
			}
			require.NoError(t, repo.associateTurnRecord(ctx, parents[1]))
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, roots[0])
			require.NoError(t, err)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			for _, id := range []int64{workerID, replyID} {
				rec, err := repo.Get(ctx, id)
				require.NoError(t, err)
				if tc.secondParent == "first" {
					require.Equal(t, root.TurnID, rec.TurnID)
					require.Equal(t, &replyID, turn.FinalRecordID)
				} else {
					require.Nil(t, rec.TurnID)
					require.Equal(t, "conflict", rec.AssociationState)
					require.Equal(t, &roots[0], turn.FinalRecordID)
				}
			}
			backlog, err := repo.TurnBacklog(ctx)
			require.NoError(t, err)
			require.Equal(t, service.RequestTurnBacklog{}, backlog)
		})
	}
}

// TestRequestTurnPostgresOrderReply 验证超过 24 小时的调用按 A、C、B 顺序处理后，C 仍能回挂到前序 B。
func TestRequestTurnPostgresOrderReply(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"same_batch", 3},
		{"restart_between_batches", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			backlogTurnFixture(t, repo, orderTurnRoot(701, "unrelated"), true)
			rootID := backlogTurnFixture(t, repo, orderTurnRoot(701, "source"), true)
			replyID := backlogTurnFixture(t, repo, orderTurnReply(701, "source"), false)
			done, err := repo.AggregateTurns(ctx, tc.limit)
			require.NoError(t, err)
			require.Equal(t, tc.limit, done)
			if tc.limit == 2 {
				root, err := repo.Get(ctx, rootID)
				require.NoError(t, err)
				require.Nil(t, root.TurnID, "前序调用应留在下一批")
				repo = &requestContentRepository{db: db}
			}
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			reply, err := repo.Get(ctx, replyID)
			require.NoError(t, err)
			require.Equal(t, root.TurnID, reply.TurnID)
			require.Equal(t, "linked", reply.AssociationState)
			require.Equal(t, root.ExpiresAt, reply.ExpiresAt)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			require.Equal(t, &rootID, turn.InputRecordID)
			require.Equal(t, &replyID, turn.FinalRecordID)
			require.EqualValues(t, 2, turn.CallCount)
			require.Equal(t, "completed", turn.ExecutionState)
			done, err = repo.AggregateTurns(ctx, 50)
			require.NoError(t, err)
			require.Zero(t, done)
		})
	}
}

// TestRequestTurnPostgresOrderSourceGuard 验证来源必须在窗口内存在，重新关联时仍须唯一且有效。
func TestRequestTurnPostgresOrderSourceGuard(t *testing.T) {
	for _, name := range []string{"missing", "late", "ambiguous", "deleted", "expired"} {
		t.Run(name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			var sourceID int64
			switch name {
			case "missing":
				// 没有同鉴权范围内的来源，即使其他用户使用相同响应标识也不可借用。
				backlogTurnFixture(t, repo, orderTurnRoot(705, "source"), true)
			case "late":
				root := orderTurnRoot(704, "source")
				id, err := repo.Begin(ctx, &root, turnFixtureText("截止后才出现的来源", "input", ""))
				require.NoError(t, err)
				finishTurnFixture(t, repo, id, root, "")
			default:
				sourceID = backlogTurnFixture(t, repo, orderTurnRoot(704, "source"), true)
			}
			replyID := backlogTurnFixture(t, repo, orderTurnReply(704, "source"), false)
			require.NoError(t, repo.associateTurnRecord(ctx, replyID))
			// 先获得唯一明确的来源，再于两次归组之间改变来源状态。
			switch name {
			case "ambiguous":
				backlogTurnFixture(t, repo, orderTurnRoot(704, "source"), true)
			case "deleted":
				require.NoError(t, repo.Delete(ctx, sourceID))
			case "expired":
				_, err := db.Exec(`UPDATE request_records SET retention_source='override',expires_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, sourceID)
				require.NoError(t, err)
			}
			advanceOrderRetry(t, db, replyID)
			aggregateTurnFixture(t, repo)
			var unlinked bool
			require.NoError(t, db.QueryRow(`SELECT turn_id IS NULL FROM request_records WHERE id=$1`, replyID).Scan(&unlinked))
			require.True(t, unlinked, "无效来源不得触发归组")
			switch name {
			case "missing", "late", "ambiguous":
				reply, err := repo.Get(ctx, replyID)
				require.NoError(t, err)
				if name == "ambiguous" {
					require.Equal(t, "conflict", reply.AssociationState)
					require.Equal(t, turnStringPointer("source_conflict"), reply.AssociationReason)
				} else {
					require.Equal(t, "unlinked", reply.AssociationState)
					require.Equal(t, turnStringPointer("association_timeout"), reply.AssociationReason)
				}
			case "deleted", "expired":
				_, err := repo.Get(ctx, replyID)
				require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			}
			done, err := repo.AggregateTurns(ctx, 50)
			require.NoError(t, err)
			require.Zero(t, done)
		})
	}
}

// TestRequestTurnPostgresOrderRetryLimit 验证前序被持续占用时，超窗续轮有限重试后退出队列。
func TestRequestTurnPostgresOrderRetryLimit(t *testing.T) {
	repo, db := turnIntegrationRepo(t)
	ctx := context.Background()
	sourceID := backlogTurnFixture(t, repo, orderTurnRoot(706, "leased"), true)
	replyID := backlogTurnFixture(t, repo, orderTurnReply(706, "leased"), false)
	_, err := db.Exec(`UPDATE request_records SET aggregate_retry_after=NOW()+INTERVAL '1 hour' WHERE id=$1`, sourceID)
	require.NoError(t, err)
	require.NoError(t, repo.associateTurnRecord(ctx, replyID))
	before, err := repo.Get(ctx, replyID)
	require.NoError(t, err)
	require.Equal(t, "pending", before.AssociationState)
	require.Nil(t, before.TurnID)
	for range 2 {
		advanceOrderRetry(t, db, replyID)
		done, err := repo.AggregateTurns(ctx, 50)
		require.NoError(t, err)
		require.Equal(t, 1, done)
	}
	after, err := repo.Get(ctx, replyID)
	require.NoError(t, err)
	require.Equal(t, "unlinked", after.AssociationState)
	require.Equal(t, turnStringPointer("association_timeout"), after.AssociationReason)
	advanceOrderRetry(t, db, replyID)
	done, err := repo.AggregateTurns(ctx, 50)
	require.NoError(t, err)
	require.Zero(t, done)

	// 已用尽复验次数的记录不能在来源最终就绪时重新进入队列。
	_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NULL WHERE id=$1`, sourceID)
	require.NoError(t, err)
	aggregateTurnFixture(t, repo)
	settled, err := repo.Get(ctx, replyID)
	require.NoError(t, err)
	require.Nil(t, settled.TurnID)
	require.Equal(t, turnStringPointer("association_timeout"), settled.AssociationReason)
}

// orderTurnTool 构造同一线程内的工具引用，避免因作用域不同掩盖来源变化。
func orderTurnTool(role, key string) service.RequestRecordLink {
	return service.RequestRecordLink{
		RefKind: "tool_call", RefRole: role, RefNamespace: "client", RefValue: key,
		ScopeKind: turnStringPointer("thread"), ScopeValue: turnStringPointer("shared"),
	}
}

// addOrderToolSource 为同一提问添加独立的工具来源调用。
func addOrderToolSource(t *testing.T, repo *requestContentRepository, role, key string) int64 {
	t.Helper()
	source := parentTurnFixtureRecord(707, role, "shared", "turn")
	source.Links = []service.RequestRecordLink{orderTurnTool("produced", key)}
	return backlogTurnFixture(t, repo, source, true)
}

// TestRequestTurnPostgresOrderCrossWindowTools 验证跨窗后的每次复验均要求全部必需工具仍指向登记时的来源。
func TestRequestTurnPostgresOrderCrossWindowTools(t *testing.T) {
	for _, tc := range []struct {
		name     string
		change   string
		rechecks int
	}{
		{"all_registered", "", 2},
		{"not_registered", "missing", 0},
		{"late_registration", "late", 0},
		{"changed", "replace", 0},
		{"changed_on_retry", "replace", 1},
		{"changed_on_last_retry", "replace", 2},
		{"deleted", "delete", 1},
		{"ambiguous", "duplicate", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			rootID := addOrderToolSource(t, repo, "root", "a")
			var sourceID, otherID int64
			if tc.change != "missing" {
				sourceID = addOrderToolSource(t, repo, "auxiliary", "b")
			}
			if tc.change == "missing" || tc.change == "replace" || tc.change == "duplicate" {
				otherID = addOrderToolSource(t, repo, "auxiliary", "other")
			}
			reply := turnFixtureRecord(707, "tool_continuation")
			reply.CallRole = "continuation"
			reply.OriginalThreadID = turnStringPointer("shared")
			reply.Links = []service.RequestRecordLink{orderTurnTool("consumed", "a"), orderTurnTool("consumed", "b")}
			replyID := crossOrderWindow(t, repo, reply, rootID, sourceID)
			if tc.change == "late" {
				_, err := db.Exec(`UPDATE request_record_links SET updated_at=resolve_deadline+INTERVAL '1 second'
					WHERE record_id=$1 AND target_record_id=$2`, replyID, sourceID)
				require.NoError(t, err)
			}
			require.NoError(t, repo.associateTurnRecord(ctx, rootID))
			for i := range tc.rechecks {
				advanceOrderRetry(t, db, replyID)
				require.NoError(t, repo.associateTurnRecord(ctx, replyID))
				waiting, err := repo.Get(ctx, replyID)
				require.NoError(t, err)
				require.Equal(t, "pending", waiting.AssociationState)
				require.Equal(t, turnStringPointer([]string{waitingAggregation, waitingAggregationLast}[i]), waiting.AssociationReason)
			}
			// 替代调用也早于截止时间且归入同一提问，只能靠逐条比对已登记的调用 ID 识别变化。
			if tc.change == "delete" {
				require.NoError(t, repo.Delete(ctx, sourceID))
			}
			if tc.change == "replace" {
				_, err := db.Exec(`UPDATE request_record_links SET ref_value='old' WHERE record_id=$1 AND ref_role='produced'`, sourceID)
				require.NoError(t, err)
			}
			if otherID != 0 {
				_, err := db.Exec(`UPDATE request_record_links SET ref_value='b' WHERE record_id=$1 AND ref_role='produced'`, otherID)
				require.NoError(t, err)
				require.NoError(t, repo.associateTurnRecord(ctx, otherID))
			}
			if sourceID != 0 && tc.change != "delete" {
				require.NoError(t, repo.associateTurnRecord(ctx, sourceID))
			}
			advanceOrderRetry(t, db, replyID)
			aggregateTurnFixture(t, repo)
			root, err := repo.Get(ctx, rootID)
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			if tc.change == "" {
				require.Equal(t, &replyID, turn.FinalRecordID)
				require.EqualValues(t, 3, turn.CallCount)
				return
			}
			var rejected bool
			require.NoError(t, db.QueryRow(`SELECT turn_id IS NULL AND (deleted_at IS NOT NULL OR association_state IN ('conflict','unlinked'))
				FROM request_records WHERE id=$1`, replyID).Scan(&rejected))
			require.True(t, rejected)
			require.NotEqual(t, &replyID, turn.FinalRecordID)
		})
	}
}

// TestRequestTurnPostgresOrderMultipleSources 验证同一提问的三个工具分批归组，不会因提前唤醒耗尽复验次数。
func TestRequestTurnPostgresOrderMultipleSources(t *testing.T) {
	for _, tc := range []struct {
		name     string
		conflict bool
	}{
		{"all_ready", false},
		{"duplicate_last_tool", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			sources := []int64{addOrderToolSource(t, repo, "root", "a"), addOrderToolSource(t, repo, "auxiliary", "b"), addOrderToolSource(t, repo, "auxiliary", "c")}
			reply := turnFixtureRecord(707, "tool_continuation")
			reply.CallRole = "continuation"
			reply.OriginalThreadID = turnStringPointer("shared")
			reply.Links = []service.RequestRecordLink{orderTurnTool("consumed", "a"), orderTurnTool("consumed", "b"), orderTurnTool("consumed", "c")}
			replyID := backlogTurnFixture(t, repo, reply, false)

			// 只放行续轮，随后逐个释放来源。每次都执行到期队列，不手工唤醒续轮。
			_, err := db.Exec(`UPDATE request_records SET aggregate_retry_after=NOW()+INTERVAL '1 hour' WHERE id IN ($1,$2,$3)`, sources[0], sources[1], sources[2])
			require.NoError(t, err)
			done, err := repo.AggregateTurns(ctx, 50)
			require.NoError(t, err)
			require.Equal(t, 1, done)
			for i, id := range sources {
				if i == 2 && tc.conflict {
					addOrderToolSource(t, repo, "auxiliary", "c")
				}
				_, err = db.Exec(`UPDATE request_records SET aggregate_retry_after=NULL WHERE id=$1`, id)
				require.NoError(t, err)
				aggregateTurnFixture(t, repo)
				if i < 2 {
					waiting, err := repo.Get(ctx, replyID)
					require.NoError(t, err)
					require.Nil(t, waiting.TurnID)
					require.Equal(t, "pending", waiting.AssociationState)
				}
			}
			root, err := repo.Get(ctx, sources[0])
			require.NoError(t, err)
			require.NotNil(t, root.TurnID)
			turn, err := repo.GetTurn(ctx, *root.TurnID)
			require.NoError(t, err)
			after, err := repo.Get(ctx, replyID)
			require.NoError(t, err)
			if tc.conflict {
				require.Nil(t, after.TurnID)
				require.Equal(t, turnStringPointer("source_conflict"), after.AssociationReason)
				require.NotEqual(t, &replyID, turn.FinalRecordID)
				return
			}
			require.Equal(t, root.TurnID, after.TurnID)
			require.Equal(t, &replyID, turn.FinalRecordID)
			require.EqualValues(t, 4, turn.CallCount)
			require.EqualValues(t, 3, turn.ToolCallCount)
		})
	}
}
