package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresParentConflictCleanup 验证冲突主输入独立删除或到期后，真实父提问的子孙调用仍可读写。
func TestRequestTurnPostgresParentConflictCleanup(t *testing.T) {
	for _, mode := range []string{"delete", "expire"} {
		t.Run(mode, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx := context.Background()
			const user = 901
			_, rootID, turn := parentTurnFixtureRoot(t, repo, user, "main", "first")
			addAux := func(thread, parentThread, parentStep string) int64 {
				t.Helper()
				aux := parentTurnFixtureRecord(user, "auxiliary", thread, "step")
				aux.Links = []service.RequestRecordLink{parentTurnFixtureLink(parentThread, parentStep)}
				id, err := repo.Begin(ctx, &aux, turnFixtureText("子任务输入", "input", ""))
				require.NoError(t, err)
				finishTurnFixture(t, repo, id, aux, "子任务回复")
				require.NoError(t, repo.aggregateTurnRecord(ctx, id))
				stored, err := repo.Get(ctx, id)
				require.NoError(t, err)
				require.Equal(t, &turn.ID, stored.TurnID)
				require.Equal(t, "linked", stored.AssociationState)
				return id
			}
			childID := addAux("child", "main", "first")
			grandchildID := addAux("grandchild", "child", "step")
			var target int64
			require.NoError(t, db.QueryRowContext(ctx, `SELECT target_record_id FROM request_record_links
				WHERE record_id=$1 AND ref_kind='parent_turn' AND relation_state='resolved'`, childID).Scan(&target))
			require.Equal(t, rootID, target)

			other := parentTurnFixtureRecord(user, "root", "main", "first")
			otherID, err := repo.Begin(ctx, &other, turnFixtureText("同名的另一条输入", "input", ""))
			require.NoError(t, err)
			finishTurnFixture(t, repo, otherID, other, "冲突输入的回复")
			require.NoError(t, repo.aggregateTurnRecord(ctx, otherID))
			conflict, err := repo.Get(ctx, otherID)
			require.NoError(t, err)
			require.Nil(t, conflict.TurnID)
			require.Equal(t, turnStringPointer("identity_input_conflict"), conflict.AssociationReason)
			if mode == "delete" {
				require.NoError(t, repo.Delete(ctx, otherID))
			} else {
				_, err = db.ExecContext(ctx, `UPDATE request_records SET retention_source='override',
					expires_at=NOW()-INTERVAL '1 minute' WHERE id=$1`, otherID)
				require.NoError(t, err)
			}

			// 清理前后都应可读，避免只保住记录行却已经删除正文。
			for _, id := range []int64{childID, grandchildID} {
				_, err = repo.Get(ctx, id)
				require.NoError(t, err)
			}
			_, err = repo.Cleanup(ctx, 500)
			require.NoError(t, err)
			_, err = repo.Get(ctx, otherID)
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
			for _, id := range []int64{childID, grandchildID} {
				for direction, text := range map[string]string{"input": "子任务输入", "output": "子任务回复"} {
					page, err := repo.Contents(ctx, id, direction, "")
					require.NoError(t, err)
					require.Len(t, page.Items, 1)
					require.Equal(t, &text, page.Items[0].TextContent)
				}
			}
			addAux("late", "main", "first")
			assertParentTurnPrimary(t, repo, turn.ID, rootID, 4, 0)

			// 若删除的是真实父提问，同名冲突标记仍在时也必须拒绝后续采集。
			require.NoError(t, repo.DeleteTurn(ctx, turn.ID))
			late := parentTurnFixtureRecord(user, "auxiliary", "after-delete", "step")
			late.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", "first")}
			_, err = repo.Begin(ctx, &late, turnFixtureText("迟到的输入", "input", ""))
			require.ErrorIs(t, err, service.ErrRequestContentNotFound)
		})
	}
}
