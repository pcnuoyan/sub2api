package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

type turnRelation struct {
	id int64
	service.RequestRecordLink
	rowVersion         string
	deadline           time.Time
	sourceQueued       bool
	registeredID       *int64
	registeredInWindow bool
	sourceInvalidated  bool
}

// associateTurnRecord 在同一事务中保存调用关系和待汇总标记，同批提问统一在关联后汇总。
func (r *requestContentRepository) associateTurnRecord(ctx context.Context, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('request-record:'||$1::text,0))`, id); err != nil {
		return err
	}
	rec, err := scanRecord(tx.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1`, id))
	if err != nil {
		return err
	}
	if rec.DeletedAt != nil {
		return tx.Commit()
	}
	// 调用、引用和登记时间使用同一个事务时刻。等待行锁跨过截止点时，仍须留下可领取的到期引用。
	var now time.Time
	var stillPending bool
	if err = tx.QueryRowContext(ctx, `SELECT NOW(), data_version>aggregated_version
		OR (request_state='in_progress' AND started_at<=NOW()-INTERVAL '24 hours')
		OR (association_state='pending' AND NOT EXISTS(SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed'))
		OR EXISTS(SELECT 1 FROM request_record_links l WHERE l.record_id=r.id AND l.ref_role='consumed'
		          AND l.relation_state='pending' AND l.retry_after<=NOW())
		FROM request_records r WHERE r.id=$1`, id).Scan(&now, &stillPending); err != nil {
		return err
	}
	if !stillPending {
		return tx.Commit()
	}
	if rec.ExpiresAt != nil && !rec.ExpiresAt.After(time.Now()) {
		return tx.Commit()
	}
	// 排队时间不能抹掉独立的用户输入。超窗根调用必须有实际输入块才允许补建。
	pastWindow := now.Sub(rec.StartedAt) >= 24*time.Hour
	hasInput := rec.Metadata["input_state"] == "captured"
	if rec.CallRole == "root" && (!hasInput || (pastWindow && rec.TurnID == nil)) {
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_record_contents WHERE record_id=$1 AND direction='input')`, id).Scan(&hasInput); err != nil {
			return err
		}
	}
	var target *int64
	if rec.TurnID != nil {
		target = rec.TurnID
	}
	if target == nil && rec.OriginalThreadID != nil && rec.OriginalTurnID != nil {
		var tid int64
		e := tx.QueryRowContext(ctx, `SELECT id FROM request_turns WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND external_thread_id=$4 AND external_turn_id=$5`, rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID).Scan(&tid)
		if e == nil {
			target = &tid
		} else if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
	}
	state, reason := "linked", ""
	if rec.AssociationState == "conflict" && (rec.AssociationReason != nil && (*rec.AssociationReason == "identity_conflict" || *rec.AssociationReason == "identity_invalid" || *rec.AssociationReason == "link_limit")) {
		state = "conflict"
		reason = *rec.AssociationReason
	}
	relations, err := loadTurnRelations(ctx, tx, id)
	if err != nil {
		return err
	}
	// 主请求的新输入保留独立提问；辅助调用即使携带任务文字也只沿明确引用归组。
	hasResolvedParent, sourceDeleted := false, false
	waitingSource, waitingParent, missingSource := false, false, false
	registeredSource := false
	if (!hasInput || rec.CallRole == "auxiliary") && state != "conflict" {
		for i := range relations {
			l := &relations[i]
			producer, issue, e := resolveTurnProducer(ctx, tx, rec, l)
			if e != nil {
				return e
			}
			// 已归组后仍可能发现来源冲突。保留的归属只用于管理原记录，不能再作为下游的关联证据。
			if issue == "" && (producer.AssociationState == "conflict" ||
				producer.TurnID != nil && producer.AssociationState != "linked") {
				issue = "source_conflict"
			}
			// 排队期间出现的晚到来源不能绕过引用本身的截止时间。
			if issue == "" && rec.TurnID == nil && pastWindow {
				switch {
				case producer.StartedAt.After(l.deadline):
					issue = "waiting_source"
				case rec.AggregatedVersion > 0:
					// 每个必需引用都要与上次登记的来源一致。首轮跨窗要求原登记也在截止前，
					// 此后仅在有限复验阶段允许登记时间随退避和提前唤醒而更新。
					firstRetry := rec.AssociationReason != nil && *rec.AssociationReason == "waiting_source"
					if l.registeredID == nil || *l.registeredID != producer.ID || (firstRetry && !l.registeredInWindow) {
						issue = "waiting_source"
					} else {
						registeredSource = true
					}
				}
			}
			if issue != "" {
				missingSource = true
				// 后续引用的冲突不能覆盖已经核实的删除事实。
				sourceDeleted = sourceDeleted || issue == "source_deleted"
				if issue == "source_conflict" || issue == "scope_missing" || issue == "source_deleted" {
					state = "conflict"
					reason = issue
					l.RelationState = "conflict"
				} else if state != "conflict" {
					state = "pending"
					reason = issue
					l.RelationState = "pending"
				}
				l.IssueCode = &issue
				continue
			}
			l.TargetRecordID = &producer.ID
			l.RelationState = "resolved"
			l.IssueCode = nil
			if producer.TurnID == nil || l.sourceQueued {
				l.sourceQueued = l.sourceQueued || producer.AssociationState == "pending"
				if l.sourceQueued {
					waitingSource = true
					waitingParent = waitingParent || l.RefKind == "parent_turn"
				} else {
					missingSource = true
				}
				if state != "conflict" {
					state = "pending"
					reason = "waiting_source"
				}
				l.RelationState = "pending"
				continue
			}
			if target != nil && *target != *producer.TurnID {
				state = "conflict"
				reason = "source_conflict"
				l.RelationState = "conflict"
				conflict := "source_conflict"
				l.IssueCode = &conflict
			} else {
				target = producer.TurnID
				if l.RefKind == "parent_turn" {
					hasResolvedParent = true
				}
			}
		}
	}
	// 明确父轮次足以定位辅助调用，缺失的工具来源仍保留待查，不阻塞主回复。
	if rec.CallRole == "auxiliary" && hasResolvedParent && state == "pending" {
		state, reason = "linked", ""
	}
	// 来源已在窗口内出现但尚未归组时，保存有界复验。任何缺失的必需来源都不能借此延期。
	var recheckAt time.Time
	if rec.TurnID == nil && pastWindow && state != "conflict" {
		rootInput := rec.CallRole == "root" && hasInput
		eligible, next, delay := backlogRetryStage(rec, registeredSource)
		eligible = eligible && (rec.CallRole == "auxiliary" || rec.CallRole == "continuation" && !hasInput)
		if eligible && next != "" && len(relations) == 0 && target == nil && rec.CallRole == "continuation" {
			waitingSource, err = pendingIdentityRoot(ctx, tx, rec)
			if err != nil {
				return err
			}
		}
		canWait := waitingSource && (!missingSource || rec.CallRole == "auxiliary" && waitingParent)
		switch {
		case rootInput, eligible && state == "linked" && target != nil:
			// 已具备完整证据，继续执行常规身份和期限检查。
		case eligible && next != "" && canWait:
			state, reason = "pending", next
			recheckAt = now.Add(delay)
		default:
			state, reason, target = "unlinked", "association_timeout", nil
		}
	}
	if target == nil && hasInput && rec.CallRole != "auxiliary" && state == "linked" {
		source := "root_capture"
		if rec.IdentitySource != nil {
			source = *rec.IdentitySource
		}
		var tid int64
		err = tx.QueryRowContext(ctx, `INSERT INTO request_turns(turn_uid,user_id,api_key_id,protocol,external_thread_id,external_turn_id,identity_source,root_record_id,started_at,last_event_at,default_retention_days,retention_source,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,$10,$11,$12) ON CONFLICT DO NOTHING RETURNING id`, uuid.NewString(), rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID, source, rec.ID, rec.StartedAt, rec.DefaultRetentionDays, rec.RetentionSource, rec.ExpiresAt).Scan(&tid)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx, `SELECT id FROM request_turns WHERE root_record_id=$1 OR (user_id=$2 AND api_key_id=$3 AND protocol=$4 AND external_thread_id=$5 AND external_turn_id=$6) ORDER BY id LIMIT 1`, rec.ID, rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID).Scan(&tid)
		}
		if err != nil {
			return err
		}
		target = &tid
		state = "linked"
	}
	var turn *service.RequestTurn
	if target != nil {
		turn, err = scanTurn(tx.QueryRowContext(ctx, `SELECT `+turnJSON("t")+` FROM request_turns t WHERE id=$1 FOR UPDATE`, *target))
		if err != nil {
			return err
		}
		if pastWindow && rec.TurnID == nil && rec.CallRole != "root" && state == "linked" && turn.StartedAt.After(rec.StartedAt.Add(24*time.Hour)) {
			state, reason = "unlinked", "association_timeout"
		}
	}
	// 从此处开始才能锁调用；Finish、期限修改、删除采用相同顺序。
	originalState := rec.AssociationState
	rec, err = scanRecord(tx.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return err
	}
	if rec.DeletedAt != nil {
		return tx.Commit()
	}
	// 等待父锁期间可能已由来源清理事务隔离本调用。下次按新状态复验，避免凭旧判断清除正文。
	if rec.AssociationState != originalState {
		return tx.Rollback()
	}
	if rec.RequestState == "in_progress" && pastWindow {
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET request_state='unknown',capture_state='partial',capture_issue_code='capture_timeout',data_version=data_version+1,updated_at=NOW() WHERE id=$1`, id)
		if err != nil {
			return err
		}
		rec.RequestState = "unknown"
		rec.CaptureState = "partial"
		rec.DataVersion++
	}
	turnGone := turn != nil && (turn.DeletedAt != nil || turn.ExpiresAt != nil && !turn.ExpiresAt.After(time.Now()))
	if sourceDeleted || turnGone {
		if err = tombstoneRecords(ctx, tx, []int64{id}); err != nil {
			return err
		}
		if rec.TurnID != nil && !turnGone {
			if err = queueInvalidatedTurn(ctx, tx, *rec.TurnID, []int64{id}, rec.CallRole == "auxiliary"); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if turn != nil && hasInput && rec.CallRole != "auxiliary" && turn.RootRecordID != nil && *turn.RootRecordID != id && rec.TurnID == nil {
		var sameMessage bool
		if rec.ClientMessageID != nil {
			err = tx.QueryRowContext(ctx, `SELECT COALESCE(client_message_id=$2,FALSE) FROM request_records WHERE id=$1`, *turn.RootRecordID, *rec.ClientMessageID).Scan(&sameMessage)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if !sameMessage {
			state = "conflict"
			reason = "identity_input_conflict"
		}
	}
	if turn != nil && rec.TurnID == nil && rec.RetentionSource == "override" && !sameExpiry(rec.ExpiresAt, turn.ExpiresAt) {
		state = "conflict"
		reason = "retention_conflict"
	}
	if target == nil && state == "linked" {
		state = "unlinked"
		reason = "missing_identity"
		if rec.OriginalThreadID != nil && rec.OriginalTurnID != nil && !pastWindow {
			state = "pending"
			reason = "waiting_root"
		}
	}
	if state != "pending" {
		recheckAt = time.Time{}
	}
	if state == "pending" && pastWindow && recheckAt.IsZero() {
		state = "unlinked"
		reason = "association_timeout"
	}
	for _, l := range relations {
		if hasInput && rec.CallRole != "auxiliary" {
			l.RelationState = "resolved"
			l.IssueCode = nil
			l.TargetRecordID = nil
		}
		if l.RelationState == "" && state == "conflict" && l.deadline.After(now) {
			// 采集阶段已确定身份无效或引用超限，重复查询截断的引用无法消除冲突。
			l.RelationState = "conflict"
			l.IssueCode = &reason
		} else if l.RelationState == "" {
			l.RelationState = "pending"
		}
		// 身份冲突时可能跳过了来源解析。必须在补齐默认状态后检查截止时间，
		// 否则已过期引用会以过去的 retry_after 永久占用重试名额。
		retryAt := nextTurnAssociationRetry(rec.StartedAt, l.deadline, now)
		if l.sourceQueued && !recheckAt.IsZero() {
			issue := waitingAggregation
			l.IssueCode, retryAt = &issue, recheckAt
		} else if !l.deadline.After(now) && l.RelationState == "pending" {
			l.RelationState = "expired"
		}
		// 解析来源在父提问加锁之前。核对来源归属和本事务内读到的行版本，
		// 防止等待期间同名来源的唤醒被旧判断覆盖。行版本只在本事务比较，不持久化。
		const updateLink = `UPDATE request_record_links SET target_record_id=$2,relation_state=$3::varchar,issue_code=$4,
			retry_after=CASE WHEN $3::varchar='pending' THEN $5::timestamptz ELSE NULL END,updated_at=NOW()
			WHERE id=$1 AND xmin::text=$7 AND ($6::bigint IS NULL OR EXISTS (
				SELECT 1 FROM request_records p WHERE p.id=$2 AND p.turn_id=$6 AND p.association_state='linked'
				AND p.deleted_at IS NULL AND (p.expires_at IS NULL OR p.expires_at>clock_timestamp())
			))`
		var expectedTurn *int64
		if state == "linked" && l.RelationState == "resolved" && l.TargetRecordID != nil {
			expectedTurn = target
		}
		result, err := tx.ExecContext(ctx, updateLink, l.id, l.TargetRecordID, l.RelationState, l.IssueCode, retryAt, expectedTurn, l.rowVersion)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return tx.Rollback()
		}
	}
	if state == "linked" && turn != nil {
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET turn_id=$2,expires_at=$3,association_state='linked',association_reason=NULL,aggregated_version=data_version,aggregate_retry_after=NULL,aggregate_waiting_since=NULL,updated_at=NOW() WHERE id=$1`, id, turn.ID, turn.ExpiresAt)
		if err != nil {
			return err
		}
		if turn.InputRecordID == nil && hasInput && rec.CallRole != "auxiliary" {
			if _, err = tx.ExecContext(ctx, `UPDATE request_turns SET input_record_id=$2 WHERE id=$1`, turn.ID, id); err != nil {
				return err
			}
		}
	} else {
		retryAt := nextTurnAssociationRetry(rec.StartedAt, rec.StartedAt.Add(24*time.Hour), now)
		if !recheckAt.IsZero() {
			retryAt = recheckAt
		}
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET association_state=$2::varchar,association_reason=$3,aggregated_version=data_version,aggregate_retry_after=CASE WHEN $2::varchar='pending' AND $4::integer=0 THEN $5::timestamptz ELSE NULL END,aggregate_waiting_since=NULL,updated_at=NOW() WHERE id=$1`, id, state, reason, len(relations), retryAt)
		if err != nil {
			return err
		}
	}
	// 已关联辅助调用仅重试缺失来源时，主提问状态、工具集合和事件时间都不变。
	retryOnly := rec.CallRole == "auxiliary" && rec.TurnID != nil && rec.DataVersion == rec.AggregatedVersion
	if state == "conflict" && rec.AssociationState != "conflict" {
		// 等待这个调用归组的下游也要及时得到冲突结论。保留原登记时间和既有复验上限。
		if _, err = tx.ExecContext(ctx, `UPDATE request_record_links SET retry_after=NOW()
			WHERE target_record_id=$1 AND ref_role='consumed' AND relation_state='pending' AND retry_after>NOW()`, id); err != nil {
			return err
		}
	}
	if rec.TurnID != nil && state == "conflict" && rec.AssociationState != "conflict" {
		if err = queueInvalidatedTurn(ctx, tx, *rec.TurnID, []int64{id}, rec.CallRole == "auxiliary"); err != nil {
			return err
		}
	} else if turn != nil && (state == "linked" || rec.TurnID != nil) && !retryOnly {
		if err = queueTurnSummary(ctx, tx, turn.ID, rec.CallRole == "auxiliary"); err != nil {
			return err
		}
	}
	if state == "linked" && rec.TurnID == nil {
		if err = wakeBacklogConsumers(ctx, tx, rec); err != nil {
			return err
		}
		if shouldWakeParentTurn(rec, turn) {
			// 截止前已存在的同名父调用可能跨窗才归组。只唤醒尚未定案或已关联的引用，
			// 保留跨窗前的登记时间，不能把早已定案的超时重新放回队列。
			if _, e := tx.ExecContext(ctx, `UPDATE request_record_links c SET relation_state='pending',retry_after=NOW(),
				updated_at=CASE WHEN c.resolve_deadline<=NOW() THEN c.updated_at ELSE NOW() END
				WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND ref_kind='parent_turn'
				AND ref_role='consumed' AND ref_namespace='client' AND scope_kind='thread'
				AND scope_value=$4 AND ref_value=$5 AND (resolve_deadline>NOW() OR resolve_deadline>=$7)
				AND (relation_state='pending' AND (resolve_deadline>NOW() OR retry_after<=NOW()
				     OR (issue_code=$8 AND NOT EXISTS (
				       SELECT 1 FROM request_records p WHERE p.user_id=$1 AND p.api_key_id=$2 AND p.protocol=$3
				         AND p.original_thread_id=$4 AND p.original_turn_id=$5 AND p.call_role IN ('root','auxiliary')
				         AND p.turn_id IS NULL AND p.association_state='pending' AND p.started_at<=c.resolve_deadline
				         AND p.deleted_at IS NULL AND (p.expires_at IS NULL OR p.expires_at>NOW())
				     )))
				     OR (relation_state='resolved' AND EXISTS (
				       SELECT 1 FROM request_records p JOIN request_records child ON child.id=c.record_id
				       WHERE p.id=c.target_record_id AND p.turn_id IS DISTINCT FROM $6
				         AND (c.resolve_deadline>NOW() OR child.association_state='linked' AND child.deleted_at IS NULL)
				     )))`, rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID, turn.ID, rec.StartedAt, waitingAggregation); e != nil {
				return e
			}
		}
		// 响应和工具来源首次归组后一次唤醒所有消费者，仍需复验相同标识的多个来源。
		if _, err = tx.ExecContext(ctx, `UPDATE request_record_links c
			SET relation_state='pending',retry_after=NOW(),updated_at=NOW()
			FROM request_record_links p
			WHERE p.record_id=$1 AND p.ref_role='produced'
			AND c.user_id=p.user_id AND c.api_key_id=p.api_key_id AND c.protocol=p.protocol
			AND c.ref_kind=p.ref_kind AND c.ref_namespace=p.ref_namespace AND c.ref_value=p.ref_value
			AND c.ref_role='consumed' AND c.resolve_deadline>NOW()`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// shouldWakeParentTurn 仅在建立主身份或关联独立的嵌套身份时唤醒消费者。
// 主轮次的工具续轮和压缩请求复用原身份，无需反复查找同一批子调用。
func shouldWakeParentTurn(rec *service.RequestRecord, turn *service.RequestTurn) bool {
	if rec.OriginalThreadID == nil || rec.OriginalTurnID == nil {
		return false
	}
	if turn.RootRecordID != nil && *turn.RootRecordID == rec.ID {
		return true
	}
	return turn.ExternalThreadID == nil || turn.ExternalTurnID == nil ||
		*turn.ExternalThreadID != *rec.OriginalThreadID || *turn.ExternalTurnID != *rec.OriginalTurnID
}

// nextTurnAssociationRetry 让缺来源任务逐步退避；关联窗口结束时仍能及时转为未关联。
func nextTurnAssociationRetry(started, deadline, now time.Time) time.Time {
	delay := 2 * time.Second
	switch age := now.Sub(started); {
	case age >= 10*time.Minute:
		delay = time.Minute
	case age >= time.Minute:
		delay = 30 * time.Second
	case age >= 10*time.Second:
		delay = 10 * time.Second
	}
	next := now.Add(delay)
	if next.After(deadline) {
		return deadline
	}
	return next
}

func sameExpiry(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
func loadTurnRelations(ctx context.Context, tx *sql.Tx, id int64) ([]turnRelation, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,xmin::text,ref_kind,ref_role,ref_namespace,ref_value,scope_kind,scope_value,resolve_deadline,
		target_record_id,updated_at<=resolve_deadline AND relation_state IN ('pending','resolved'),
		COALESCE(issue_code='source_conflict',FALSE)
		FROM request_record_links WHERE record_id=$1 AND ref_role='consumed' ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []turnRelation{}
	for rows.Next() {
		var l turnRelation
		if err = rows.Scan(&l.id, &l.rowVersion, &l.RefKind, &l.RefRole, &l.RefNamespace, &l.RefValue, &l.ScopeKind, &l.ScopeValue,
			&l.deadline, &l.registeredID, &l.registeredInWindow, &l.sourceInvalidated); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
func resolveTurnProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l *turnRelation) (*service.RequestRecord, string, error) {
	if l.RefKind == "parent_turn" {
		return resolveParentTurnProducer(ctx, tx, rec, l)
	}
	if l.RefKind != "response" && (l.ScopeKind == nil || l.ScopeValue == nil) {
		return nil, "scope_missing", nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+recordJSON("r")+` FROM request_record_links p JOIN request_records r ON r.id=p.record_id WHERE p.user_id=$1 AND p.api_key_id=$2 AND p.protocol=$3 AND p.ref_kind=$4 AND p.ref_namespace=$5 AND p.ref_value=$6 AND p.ref_role='produced' AND p.record_id<>$7 AND ($8::text IS NULL OR r.original_thread_id IS NULL OR r.original_thread_id=$8) AND ($4='response' OR (p.scope_kind=$9 AND p.scope_value=$10)) ORDER BY r.id LIMIT 2`, rec.UserID, rec.APIKeyID, rec.Protocol, l.RefKind, l.RefNamespace, l.RefValue, rec.ID, rec.OriginalThreadID, l.ScopeKind, l.ScopeValue)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	producers := []*service.RequestRecord{}
	for rows.Next() {
		p, e := scanRecord(rows)
		if e != nil {
			return nil, "", e
		}
		producers = append(producers, p)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if len(producers) == 0 {
		return nil, "waiting_source", nil
	}
	if len(producers) > 1 {
		return nil, "source_conflict", nil
	}
	p := producers[0]
	// 异步问答回执来自用户消息。即使当前轮次尚未建组，也不能凭同线程的工具 ID 跨轮归组。
	if rec.Metadata["question_reply"] == true && l.RefKind == "tool_call" &&
		(rec.OriginalThreadID == nil || p.OriginalThreadID == nil || *rec.OriginalThreadID != *p.OriginalThreadID ||
			rec.OriginalTurnID == nil || p.OriginalTurnID == nil || *rec.OriginalTurnID != *p.OriginalTurnID) {
		return nil, "source_conflict", nil
	}
	// 旧辅助来源已被清理并隔离时，其他引用重试或迟到的完成事件不能再沿该边删除下游正文。
	// 只保留同一提问中已登记的冲突关系，其他独立来源仍按实际删除状态处理。
	if p.DeletedAt != nil && p.CallRole == "auxiliary" && rec.AssociationState == "conflict" && l.sourceInvalidated &&
		l.registeredID != nil && *l.registeredID == p.ID && rec.TurnID != nil && p.TurnID != nil && *rec.TurnID == *p.TurnID {
		l.TargetRecordID = l.registeredID
		return nil, "source_conflict", nil
	}
	if p.DeletedAt != nil || p.ExpiresAt != nil && !p.ExpiresAt.After(time.Now()) {
		return nil, "source_deleted", nil
	}
	return p, "", nil
}

// resolveParentTurnProducer 仅用同用户、同密钥、同协议下的完整父线程和父轮次跨线程关联。
func resolveParentTurnProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l *turnRelation) (*service.RequestRecord, string, error) {
	if rec.CallRole != "auxiliary" || l.RefNamespace != "client" || l.ScopeKind == nil || *l.ScopeKind != "thread" || l.ScopeValue == nil || *l.ScopeValue == "" {
		return nil, "scope_missing", nil
	}
	turn, err := scanTurn(tx.QueryRowContext(ctx, `SELECT `+turnJSON("t")+` FROM request_turns t WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND external_thread_id=$4 AND external_turn_id=$5`, rec.UserID, rec.APIKeyID, rec.Protocol, l.ScopeValue, l.RefValue))
	if errors.Is(err, service.ErrRequestContentNotFound) || errors.Is(err, sql.ErrNoRows) {
		return resolveNestedParentProducer(ctx, tx, rec, l)
	}
	if err != nil {
		return nil, "", err
	}
	if turn.DeletedAt != nil || turn.ExpiresAt != nil && !turn.ExpiresAt.After(time.Now()) {
		return nil, "source_deleted", nil
	}
	if turn.RootRecordID == nil {
		return nil, "waiting_source", nil
	}
	producer, err := scanRecord(tx.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1`, turn.RootRecordID))
	if errors.Is(err, service.ErrRequestContentNotFound) || errors.Is(err, sql.ErrNoRows) {
		return nil, "waiting_source", nil
	}
	if err != nil {
		return nil, "", err
	}
	if producer.DeletedAt != nil || producer.ExpiresAt != nil && !producer.ExpiresAt.After(time.Now()) {
		return nil, "source_deleted", nil
	}
	return producer, "", nil
}

// resolveNestedParentProducer 处理子代理继续派生的辅助调用；所有已知父调用必须指向同一提问。
func resolveNestedParentProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l *turnRelation) (*service.RequestRecord, string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.turn_id,r.deleted_at IS NOT NULL OR r.expires_at<=NOW() OR t.deleted_at IS NOT NULL OR t.expires_at<=NOW(),r.association_state,r.started_at,r.call_role FROM request_records r LEFT JOIN request_turns t ON t.id=r.turn_id WHERE r.user_id=$1 AND r.api_key_id=$2 AND r.protocol=$3 AND r.original_thread_id=$4 AND r.original_turn_id=$5 AND r.id<>$6 ORDER BY r.id LIMIT 513`, rec.UserID, rec.APIKeyID, rec.Protocol, l.ScopeValue, l.RefValue, rec.ID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var producer, queued *service.RequestRecord
	count, queuedCount := 0, 0
	for rows.Next() {
		var id int64
		var turnID *int64
		var dead sql.NullBool
		var state, role string
		var started time.Time
		if err = rows.Scan(&id, &turnID, &dead, &state, &started, &role); err != nil {
			return nil, "", err
		}
		count++
		if count > 512 || state == "conflict" {
			return nil, "source_conflict", nil
		}
		if dead.Valid && dead.Bool {
			return nil, "source_deleted", nil
		}
		if turnID == nil && state == "pending" && (role == "root" || role == "auxiliary") && !started.After(l.deadline) {
			queuedCount++
			if queued == nil || l.registeredID != nil && *l.registeredID == id {
				queued = &service.RequestRecord{ID: id, StartedAt: started, AssociationState: state}
			}
		}
		if turnID == nil || state != "linked" {
			continue
		}
		if producer != nil && *producer.TurnID != *turnID {
			return nil, "source_conflict", nil
		}
		if producer == nil || producer.StartedAt.After(l.deadline) && !started.After(l.deadline) ||
			l.registeredID != nil && *l.registeredID == id && !started.After(l.deadline) {
			producer = &service.RequestRecord{ID: id, TurnID: turnID, StartedAt: started, AssociationState: state}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	// 截止前就登记唯一排队父调用的 ID，跨窗复查只能沿用该来源。
	if producer == nil && queuedCount == 1 {
		return queued, "", nil
	}
	if producer == nil {
		return nil, "waiting_source", nil
	}
	// 先归组的父代理不能代替尚在排队的同名代理作出结论。保留已登记的身份，
	// 等候其他候选归组后再验证它们是否都指向同一个提问。
	if rec.TurnID == nil && queuedCount > 0 {
		l.sourceQueued = true
		if l.registeredID != nil && *l.registeredID == queued.ID {
			return queued, "", nil
		}
	}
	return producer, "", nil
}
