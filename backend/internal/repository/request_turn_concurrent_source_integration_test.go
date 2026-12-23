package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// TestRequestTurnPostgresConcurrentSource 验证归组等待父提问行锁时，另一提问发布同名来源不会被旧结论覆盖。
func TestRequestTurnPostgresConcurrentSource(t *testing.T) {
	for _, kind := range []string{"response", "tool_call", "parent_turn"} {
		t.Run(kind, func(t *testing.T) {
			repo, db := turnIntegrationRepo(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			const user = 733
			_, firstID, first := parentTurnFixtureRoot(t, repo, user, "main", "first")
			_, secondID, second := parentTurnFixtureRoot(t, repo, user, "main", "second")
			publish := func(step string) {
				t.Helper()
				source := parentTurnFixtureRecord(user, "auxiliary", "shared", "task")
				source.Links = []service.RequestRecordLink{parentTurnFixtureLink("main", step)}
				id, err := repo.Begin(ctx, &source, nil)
				require.NoError(t, err)
				switch kind {
				case "response":
					source.ClientResponseID = turnStringPointer("duplicate")
				case "tool_call":
					source.Links = append(source.Links, orderTurnTool("produced", "duplicate"))
				}
				finishTurnFixture(t, repo, id, source, "同名来源")
				require.NoError(t, repo.associateTurnRecord(ctx, id))
			}
			publish("first")
			child := orderTurnReply(user, "duplicate")
			child.OriginalThreadID = turnStringPointer("shared")
			switch kind {
			case "tool_call":
				child.PreviousResponseID = nil
				child.Links = []service.RequestRecordLink{orderTurnTool("consumed", "duplicate")}
			case "parent_turn":
				child = parentTurnFixtureRecord(user, "auxiliary", "worker", "step")
				child.Links = []service.RequestRecordLink{parentTurnFixtureLink("shared", "task")}
			}
			id, err := repo.Begin(ctx, &child, nil)
			require.NoError(t, err)
			finishTurnFixture(t, repo, id, child, "不能采信的回复")

			// 旧来源始终保持有效，只有在持锁后重新检查来源唯一性或识别并发唤醒才能发现冲突。
			blocker, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer blocker.Rollback()
			_, err = blocker.ExecContext(ctx, `SELECT id FROM request_turns WHERE id=$1 FOR UPDATE`, first.ID)
			require.NoError(t, err)
			done := startBlockedAssociation(t, ctx, repo, blocker, id)
			publish("second")
			require.NoError(t, blocker.Rollback())
			require.NoError(t, <-done)
			aggregateTurnFixture(t, repo)

			stored, err := repo.Get(ctx, id)
			require.NoError(t, err)
			require.Equal(t, "conflict", stored.AssociationState)
			require.Equal(t, turnStringPointer("source_conflict"), stored.AssociationReason)
			require.Nil(t, stored.TurnID)
			var toolCount int64
			if kind == "tool_call" {
				toolCount = 1
			}
			assertParentTurnPrimary(t, repo, first.ID, firstID, 2, toolCount)
			assertParentTurnPrimary(t, repo, second.ID, secondID, 2, toolCount)
		})
	}
}
