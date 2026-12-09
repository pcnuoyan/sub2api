package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

type turnRelation struct {
	id int64
	service.RequestRecordLink
	deadline time.Time
}

func (r *requestContentRepository) aggregateTurnRecord(ctx context.Context, id int64) error {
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
	var stillPending bool
	if err = tx.QueryRowContext(ctx, `SELECT data_version>aggregated_version OR (request_state='in_progress' AND started_at<=NOW()-INTERVAL '24 hours') OR (association_state='pending' AND NOT EXISTS(SELECT 1 FROM request_record_links p WHERE p.record_id=r.id AND p.ref_role='consumed')) OR EXISTS(SELECT 1 FROM request_record_links l WHERE l.record_id=r.id AND l.ref_role='consumed' AND l.relation_state='pending' AND l.retry_after<=NOW()) FROM request_records r WHERE r.id=$1`, id).Scan(&stillPending); err != nil {
		return err
	}
	if !stillPending {
		return tx.Commit()
	}
	now := time.Now()
	if rec.ExpiresAt != nil && !rec.ExpiresAt.After(now) {
		return tx.Commit()
	}
	hasInput := rec.Metadata["input_state"] == "captured"
	if !hasInput && rec.CallRole == "root" {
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
	hasResolvedParent := false
	if (!hasInput || rec.CallRole == "auxiliary") && state != "conflict" {
		for i := range relations {
			l := &relations[i]
			producer, issue, e := resolveTurnProducer(ctx, tx, rec, *l)
			if e != nil {
				return e
			}
			if issue != "" {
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
			if producer.TurnID == nil {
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
				l.IssueCode = &reason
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
	if rec.TurnID == nil && time.Since(rec.StartedAt) > 24*time.Hour {
		state = "unlinked"
		reason = "association_timeout"
		target = nil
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
	}
	// 从此处开始才能锁调用；Finish、期限修改、删除采用相同顺序。
	rec, err = scanRecord(tx.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return err
	}
	if rec.DeletedAt != nil {
		return tx.Commit()
	}
	if rec.RequestState == "in_progress" && time.Since(rec.StartedAt) > 24*time.Hour {
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET request_state='unknown',capture_state='partial',capture_issue_code='capture_timeout',data_version=data_version+1,updated_at=NOW() WHERE id=$1`, id)
		if err != nil {
			return err
		}
		rec.RequestState = "unknown"
		rec.CaptureState = "partial"
	}
	if reason == "source_deleted" {
		if err = tombstoneRecords(ctx, tx, []int64{id}); err != nil {
			return err
		}
		return tx.Commit()
	}
	if turn != nil && (turn.DeletedAt != nil || turn.ExpiresAt != nil && !turn.ExpiresAt.After(time.Now())) {
		if err = tombstoneRecords(ctx, tx, []int64{id}); err != nil {
			return err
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
		if rec.OriginalThreadID != nil && rec.OriginalTurnID != nil && time.Since(rec.StartedAt) < 24*time.Hour {
			state = "pending"
			reason = "waiting_root"
		}
	}
	if state == "pending" && time.Since(rec.StartedAt) > 24*time.Hour {
		state = "unlinked"
		reason = "association_timeout"
	}
	for _, l := range relations {
		if hasInput && rec.CallRole != "auxiliary" {
			l.RelationState = "resolved"
			l.IssueCode = nil
			l.TargetRecordID = nil
		}
		if !l.deadline.After(time.Now()) && l.RelationState == "pending" {
			l.RelationState = "expired"
		}
		if l.RelationState == "" {
			l.RelationState = "pending"
		}
		retryAt := nextTurnAssociationRetry(rec.StartedAt, l.deadline, time.Now())
		_, err = tx.ExecContext(ctx, `UPDATE request_record_links SET target_record_id=$2,relation_state=$3::varchar,issue_code=$4,retry_after=CASE WHEN $3::varchar='pending' THEN $5::timestamptz ELSE NULL END,updated_at=NOW() WHERE id=$1`, l.id, l.TargetRecordID, l.RelationState, l.IssueCode, retryAt)
		if err != nil {
			return err
		}
	}
	if state == "linked" && turn != nil {
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET turn_id=$2,expires_at=$3,association_state='linked',association_reason=NULL,aggregated_version=data_version,aggregate_retry_after=NULL,updated_at=NOW() WHERE id=$1`, id, turn.ID, turn.ExpiresAt)
		if err != nil {
			return err
		}
		if turn.InputRecordID == nil && hasInput && rec.CallRole != "auxiliary" {
			if _, err = tx.ExecContext(ctx, `UPDATE request_turns SET input_record_id=$2 WHERE id=$1`, turn.ID, id); err != nil {
				return err
			}
		}
	} else {
		retryAt := nextTurnAssociationRetry(rec.StartedAt, rec.StartedAt.Add(24*time.Hour), time.Now())
		_, err = tx.ExecContext(ctx, `UPDATE request_records SET association_state=$2::varchar,association_reason=$3,aggregated_version=data_version,aggregate_retry_after=CASE WHEN $2::varchar='pending' AND $4::integer=0 THEN $5::timestamptz ELSE NULL END,updated_at=NOW() WHERE id=$1`, id, state, reason, len(relations), retryAt)
		if err != nil {
			return err
		}
	}
	if turn != nil {
		if err = recomputeTurn(ctx, tx, turn.ID); err != nil {
			return err
		}
	}
	// 前序首次归组后唤醒已落库的续轮；普通重复处理不反复制造新的待办。
	if state == "linked" && rec.TurnID == nil {
		if rec.OriginalThreadID != nil && rec.OriginalTurnID != nil {
			if _, e := tx.ExecContext(ctx, `UPDATE request_record_links SET relation_state='pending',retry_after=NOW(),updated_at=NOW() WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND ref_kind='parent_turn' AND ref_role='consumed' AND ref_namespace='client' AND scope_kind='thread' AND scope_value=$4 AND ref_value=$5 AND resolve_deadline>NOW()`, rec.UserID, rec.APIKeyID, rec.Protocol, rec.OriginalThreadID, rec.OriginalTurnID); e != nil {
				return e
			}
		}
		rows, e := tx.QueryContext(ctx, `SELECT ref_kind,ref_namespace,ref_value FROM request_record_links WHERE record_id=$1 AND ref_role='produced'`, id)
		if e != nil {
			return e
		}
		refs := [][3]string{}
		for rows.Next() {
			var ref [3]string
			if e = rows.Scan(&ref[0], &ref[1], &ref[2]); e != nil {
				rows.Close()
				return e
			}
			refs = append(refs, ref)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		for _, ref := range refs {
			if e = wakeReferenceConsumers(ctx, tx, rec.UserID, rec.APIKeyID, rec.Protocol, ref[0], ref[1], ref[2]); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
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
	rows, err := tx.QueryContext(ctx, `SELECT id,ref_kind,ref_role,ref_namespace,ref_value,scope_kind,scope_value,resolve_deadline FROM request_record_links WHERE record_id=$1 AND ref_role='consumed' ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []turnRelation{}
	for rows.Next() {
		var l turnRelation
		if err = rows.Scan(&l.id, &l.RefKind, &l.RefRole, &l.RefNamespace, &l.RefValue, &l.ScopeKind, &l.ScopeValue, &l.deadline); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
func resolveTurnProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l turnRelation) (*service.RequestRecord, string, error) {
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
	if p.DeletedAt != nil || p.ExpiresAt != nil && !p.ExpiresAt.After(time.Now()) {
		return nil, "source_deleted", nil
	}
	return p, "", nil
}

// resolveParentTurnProducer 仅用同用户、同密钥、同协议下的完整父线程和父轮次跨线程关联。
func resolveParentTurnProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l turnRelation) (*service.RequestRecord, string, error) {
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
func resolveNestedParentProducer(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, l turnRelation) (*service.RequestRecord, string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id,r.turn_id,r.deleted_at IS NOT NULL OR r.expires_at<=NOW() OR t.deleted_at IS NOT NULL OR t.expires_at<=NOW(),r.association_state FROM request_records r LEFT JOIN request_turns t ON t.id=r.turn_id WHERE r.user_id=$1 AND r.api_key_id=$2 AND r.protocol=$3 AND r.original_thread_id=$4 AND r.original_turn_id=$5 AND r.id<>$6 ORDER BY r.id LIMIT 513`, rec.UserID, rec.APIKeyID, rec.Protocol, l.ScopeValue, l.RefValue, rec.ID)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var producer *service.RequestRecord
	count := 0
	for rows.Next() {
		var id int64
		var turnID *int64
		var dead sql.NullBool
		var state string
		if err = rows.Scan(&id, &turnID, &dead, &state); err != nil {
			return nil, "", err
		}
		count++
		if count > 512 || state == "conflict" {
			return nil, "source_conflict", nil
		}
		if dead.Valid && dead.Bool {
			return nil, "source_deleted", nil
		}
		if turnID == nil || state != "linked" {
			continue
		}
		if producer != nil && *producer.TurnID != *turnID {
			return nil, "source_conflict", nil
		}
		if producer == nil {
			producer = &service.RequestRecord{ID: id, TurnID: turnID}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if producer == nil {
		return nil, "waiting_source", nil
	}
	return producer, "", nil
}

// recomputeTurn 只读取元数据与阶段存在性；最终候选必须具有可验证的因果末端。
func recomputeTurn(ctx context.Context, tx *sql.Tx, id int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT `+recordJSON("r")+`,EXISTS(SELECT 1 FROM request_record_contents c WHERE c.record_id=r.id AND c.direction='output') FROM request_records r WHERE turn_id=$1 AND deleted_at IS NULL ORDER BY id`, id)
	if err != nil {
		return err
	}
	records := []service.RequestRecord{}
	visible := map[int64]bool{}
	for rows.Next() {
		var raw []byte
		var has bool
		if err = rows.Scan(&raw, &has); err != nil {
			rows.Close()
			return err
		}
		var rec service.RequestRecord
		if err = json.Unmarshal(raw, &rec); err != nil {
			rows.Close()
			return err
		}
		records = append(records, rec)
		visible[rec.ID] = has
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	state, capture, evidence, issue := "in_progress", "pending", "none", ""
	var final *int64
	var completed *time.Time
	var last time.Time
	toolCount, mainToolCount := int64(0), int64(0)
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT(l.ref_namespace,l.ref_value,COALESCE(l.scope_kind,''),COALESCE(l.scope_value,''))),COUNT(DISTINCT(l.ref_namespace,l.ref_value,COALESCE(l.scope_kind,''),COALESCE(l.scope_value,''))) FILTER (WHERE r.call_role<>'auxiliary') FROM request_record_links l JOIN request_records r ON r.id=l.record_id WHERE r.turn_id=$1 AND r.deleted_at IS NULL AND l.ref_kind='tool_call' AND l.ref_role='produced'`, id).Scan(&toolCount, &mainToolCount); err != nil {
		return err
	}
	candidates := []service.RequestRecord{}
	conflict := false
	pending := false
	allDone := true
	allCapture := true
	mainCount := 0
	for _, rec := range records {
		if rec.CallRole != "auxiliary" {
			mainCount++
		}
	}
	for _, rec := range records {
		event := rec.StartedAt
		if rec.CompletedAt != nil {
			event = *rec.CompletedAt
		}
		if event.After(last) {
			last = event
		}
		if rec.CallRole == "auxiliary" {
			continue
		}
		if rec.AssociationState == "conflict" {
			conflict = true
		}
		if rec.RequestState == "in_progress" {
			allDone = false
		}
		if rec.CaptureState != "complete" {
			allCapture = false
		}
		if rec.CaptureState == "partial" || rec.CaptureState == "failed" || rec.CaptureState == "unsupported" {
			capture = "partial"
		}
		confirmed := rec.CompletionEvidence == "final_phase" || rec.CompletionEvidence == "protocol_end" || rec.CompletionEvidence == "single_response" && mainCount == 1 && mainToolCount == 0
		if confirmed && rec.RequestState == "completed" && rec.DeliveryState == "written" && visible[rec.ID] {
			candidates = append(candidates, rec)
		}
		if rec.Metadata["output_state"] == "tool_only" {
			state = "waiting_tool"
		}
		if rec.RequestState == "failed" {
			state = "failed"
		}
		if rec.RequestState == "interrupted" {
			state = "interrupted"
		}
	}
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_record_links l JOIN request_records r ON r.id=l.record_id WHERE r.turn_id=$1 AND r.deleted_at IS NULL AND l.ref_role='consumed' AND l.relation_state IN ('pending','conflict','expired') AND r.call_role='continuation')`, id).Scan(&pending); err != nil {
		return err
	}
	if allCapture {
		capture = "complete"
	}
	if len(candidates) == 1 && !conflict && !pending && allDone {
		winner := candidates[0]
		final = &winner.ID
		completed = winner.CompletedAt
		evidence = winner.CompletionEvidence
		state = "completed"
	} else if len(candidates) > 1 && !conflict && !pending && allDone {
		// 候选必须沿已解析的响应/工具引用到达唯一后继；入库时间不参与选择。
		for _, candidate := range candidates {
			afterAll := true
			for _, other := range candidates {
				if candidate.ID == other.ID {
					continue
				}
				var reachable bool
				err = tx.QueryRowContext(ctx, `WITH RECURSIVE ancestors(id,path,depth) AS (SELECT $1::bigint,ARRAY[$1::bigint],0 UNION ALL SELECT l.target_record_id,a.path||l.target_record_id,a.depth+1 FROM ancestors a JOIN request_record_links l ON l.record_id=a.id WHERE l.target_record_id IS NOT NULL AND l.relation_state='resolved' AND NOT l.target_record_id=ANY(a.path) AND a.depth<256) SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=$2)`, candidate.ID, other.ID).Scan(&reachable)
				if err != nil {
					return err
				}
				if !reachable {
					afterAll = false
					break
				}
			}
			if afterAll {
				winner := candidate
				final = &winner.ID
				completed = winner.CompletedAt
				evidence = winner.CompletionEvidence
				state = "completed"
				break
			}
		}
		if final == nil {
			state = "unknown"
			issue = "multiple_final_candidates"
		}
	} else if allDone && state != "failed" && state != "interrupted" && state != "waiting_tool" {
		state = "unknown"
	}
	if conflict || pending {
		state = "unknown"
		issue = "association_unconfirmed"
		final = nil
		completed = nil
		evidence = "none"
	}
	if !allDone && !conflict && !pending {
		state = "in_progress"
		final = nil
		completed = nil
		evidence = "none"
	}
	if final != nil {
		var hasLater bool
		err = tx.QueryRowContext(ctx, `WITH RECURSIVE descendants(id,path,depth) AS (SELECT $1::bigint,ARRAY[$1::bigint],0 UNION ALL SELECT l.record_id,d.path||l.record_id,d.depth+1 FROM descendants d JOIN request_record_links l ON l.target_record_id=d.id JOIN request_records r ON r.id=l.record_id WHERE r.turn_id=$2 AND r.call_role<>'auxiliary' AND l.relation_state='resolved' AND NOT l.record_id=ANY(d.path) AND d.depth<256) SELECT EXISTS(SELECT 1 FROM descendants WHERE id<>$1)`, *final, id).Scan(&hasLater)
		if err != nil {
			return err
		}
		if hasLater {
			state = "unknown"
			issue = "final_superseded"
			final = nil
			completed = nil
			evidence = "none"
		}
	}
	if last.IsZero() {
		last = time.Now()
	}
	_, err = tx.ExecContext(ctx, `UPDATE request_turns SET execution_state=$2,capture_state=$3,completion_evidence=$4,issue_code=NULLIF($5,''),final_record_id=$6,completed_at=$7,call_count=$8,tool_call_count=$9,last_event_at=$10,aggregate_version=aggregate_version+1,updated_at=NOW() WHERE id=$1 AND deleted_at IS NULL`, id, state, capture, evidence, issue, final, completed, len(records), toolCount, last)
	return err
}
