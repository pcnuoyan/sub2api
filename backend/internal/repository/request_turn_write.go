package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// recordVisible 同时检查父提问和已知删除身份，迟到调用不能绕过删除保护。
func recordVisible(a string) string {
	return a + `.deleted_at IS NULL AND (` + a + `.expires_at IS NULL OR ` + a + `.expires_at>NOW()) AND (` + a + `.turn_id IS NULL OR EXISTS(SELECT 1 FROM request_turns vt WHERE vt.id=` + a + `.turn_id AND vt.deleted_at IS NULL AND (vt.expires_at IS NULL OR vt.expires_at>NOW()))) AND NOT EXISTS(SELECT 1 FROM request_turns dt WHERE dt.user_id=` + a + `.user_id AND dt.api_key_id=` + a + `.api_key_id AND dt.protocol=` + a + `.protocol AND dt.external_thread_id=` + a + `.original_thread_id AND dt.external_turn_id=` + a + `.original_turn_id AND (dt.deleted_at IS NOT NULL OR dt.expires_at<=NOW())) AND NOT ` + deletedParentTurnExists(a)
}

// deletedParentTurnExists 让尚未归组的辅助调用同样遵守显式父提问的删除及到期状态。
func deletedParentTurnExists(a string, includeUnconfirmed ...bool) string {
	seed := `SELECT pl.scope_value::text,pl.ref_value::text,1 FROM request_record_links pl WHERE pl.record_id=` + a + `.id AND ` + a + `.call_role='auxiliary' AND pl.ref_kind='parent_turn' AND pl.ref_role='consumed' AND pl.ref_namespace='client' AND pl.scope_kind='thread'`
	failClosed := len(includeUnconfirmed) == 0 || includeUnconfirmed[0]
	return `EXISTS(` + parentIdentityCTE(seed, a+`.user_id`, a+`.api_key_id`, a+`.protocol`) + ` SELECT 1 FROM parent_identities pi WHERE ` + deletedParentIdentityPredicate(a+`.user_id`, a+`.api_key_id`, a+`.protocol`, failClosed) + `)`
}

// parentIdentityCTE 只沿同一鉴权范围内的明确父身份遍历，去重并限制深度，阻止循环无限展开。
func parentIdentityCTE(seed, user, key, protocol string) string {
	return `WITH RECURSIVE parent_identities(thread_id,turn_id,depth) AS (` + seed + ` UNION SELECT l.scope_value::text,l.ref_value::text,pi.depth+1 FROM parent_identities pi JOIN request_records pr ON pr.user_id=` + user + ` AND pr.api_key_id=` + key + ` AND pr.protocol=` + protocol + ` AND pr.original_thread_id=pi.thread_id AND pr.original_turn_id=pi.turn_id JOIN request_record_links l ON l.record_id=pr.id AND l.ref_kind='parent_turn' AND l.ref_role='consumed' AND l.ref_namespace='client' AND l.scope_kind='thread' WHERE pi.depth<32 AND pr.call_role='auxiliary')`
}

// deletedParentIdentityPredicate 统一判断读取、迟到写入和清理时的父身份是否已失效。
// 已有明确根调用时，同名但未归组的冲突主输入不能代表该父提问。嵌套父代理仍逐个核对。
func deletedParentIdentityPredicate(user, key, protocol string, includeUnconfirmed bool) string {
	deleted := `EXISTS(SELECT 1 FROM request_turns pt WHERE pt.user_id=` + user + ` AND pt.api_key_id=` + key + ` AND pt.protocol=` + protocol + ` AND pt.external_thread_id=pi.thread_id AND pt.external_turn_id=pi.turn_id AND (pt.deleted_at IS NOT NULL OR pt.expires_at<=NOW()))
	OR EXISTS(
		SELECT 1 FROM request_records pr LEFT JOIN request_turns pt ON pt.id=pr.turn_id
		WHERE pr.user_id=` + user + ` AND pr.api_key_id=` + key + ` AND pr.protocol=` + protocol + `
		  AND pr.original_thread_id=pi.thread_id AND pr.original_turn_id=pi.turn_id
		  AND (pr.deleted_at IS NOT NULL OR pr.expires_at<=NOW() OR pt.deleted_at IS NOT NULL OR pt.expires_at<=NOW())
		  AND NOT (pr.turn_id IS NULL AND pr.call_role='root' AND pr.association_state='conflict' AND EXISTS (
			SELECT 1 FROM request_turns rt
			WHERE rt.user_id=pr.user_id AND rt.api_key_id=pr.api_key_id AND rt.protocol=pr.protocol
			  AND rt.external_thread_id=pr.original_thread_id AND rt.external_turn_id=pr.original_turn_id
			  AND rt.root_record_id<>pr.id AND ` + turnVisible("rt") + `
		  ))
	)`
	if !includeUnconfirmed {
		return deleted
	}
	// 读取和新增正文对无法确认的深链保守拒绝；清理不能据此永久删除已有正文。
	return deleted + ` OR (pi.depth>=32 AND EXISTS(SELECT 1 FROM request_records pr JOIN request_record_links pl ON pl.record_id=pr.id WHERE pr.user_id=` + user + ` AND pr.api_key_id=` + key + ` AND pr.protocol=` + protocol + ` AND pr.original_thread_id=pi.thread_id AND pr.original_turn_id=pi.turn_id AND pr.call_role='auxiliary' AND pl.ref_kind='parent_turn' AND pl.ref_role='consumed' AND pl.ref_namespace='client' AND pl.scope_kind='thread'))`
}
func turnVisible(a string) string {
	return a + `.deleted_at IS NULL AND (` + a + `.expires_at IS NULL OR ` + a + `.expires_at>NOW())`
}

// lockContentRecord 先锁父提问再锁调用；同调用的归组以事务咨询锁协调身份读取。
func lockContentRecord(ctx context.Context, tx *sql.Tx, id int64) (*service.RequestRecord, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('request-record:'||$1::text,0))`, id); err != nil {
		return nil, err
	}
	var parent *int64
	if err := tx.QueryRowContext(ctx, `SELECT turn_id FROM request_records WHERE id=$1`, id).Scan(&parent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrRequestContentNotFound
		}
		return nil, err
	}
	if parent != nil {
		var pid int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM request_turns t WHERE id=$1 AND `+turnVisible("t")+` FOR UPDATE`, *parent).Scan(&pid); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, service.ErrRequestContentNotFound
			}
			return nil, err
		}
	}
	return scanRecord(tx.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1 AND `+recordVisible("r")+` FOR UPDATE`, id))
}

// rejectDeletedCapture 拒绝已知轮次或引用的迟到正文，查询仅用白名单标识。
func rejectDeletedCapture(ctx context.Context, tx *sql.Tx, r *service.RequestRecord) error {
	if r.OriginalThreadID != nil && r.OriginalTurnID != nil {
		var deleted bool
		err := tx.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL OR (expires_at IS NOT NULL AND expires_at<=clock_timestamp()) FROM request_turns WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND external_thread_id=$4 AND external_turn_id=$5 FOR SHARE`, r.UserID, r.APIKeyID, r.Protocol, r.OriginalThreadID, r.OriginalTurnID).Scan(&deleted)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if deleted {
			return service.ErrRequestContentNotFound
		}
	}
	if r.Metadata["input_state"] == "captured" && r.CallRole != "auxiliary" {
		return nil
	}
	links := append([]service.RequestRecordLink{}, r.Links...)
	if r.PreviousResponseID != nil {
		links = append(links, service.RequestRecordLink{RefKind: "response", RefRole: "consumed", RefNamespace: "client", RefValue: *r.PreviousResponseID})
	}
	for _, l := range links {
		if l.RefRole != "consumed" {
			continue
		}
		var dead bool
		if l.RefKind == "parent_turn" {
			if r.CallRole != "auxiliary" || l.RefNamespace != "client" || l.ScopeKind == nil || *l.ScopeKind != "thread" || l.ScopeValue == nil {
				continue
			}
			if err := rejectDeletedParentCapture(ctx, tx, r, l); err != nil {
				return err
			}
			continue
		}
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_record_links p JOIN request_records r ON r.id=p.record_id LEFT JOIN request_turns t ON t.id=r.turn_id WHERE p.user_id=$1 AND p.api_key_id=$2 AND p.protocol=$3 AND p.ref_kind=$4 AND p.ref_namespace=$5 AND p.ref_value=$6 AND p.ref_role='produced' AND ($7::text IS NULL OR r.original_thread_id=$7 OR r.original_thread_id IS NULL) AND ($4='response' OR (p.scope_kind=$8 AND p.scope_value=$9)) AND (r.deleted_at IS NOT NULL OR r.expires_at<=NOW() OR t.deleted_at IS NOT NULL OR t.expires_at<=NOW()))`, r.UserID, r.APIKeyID, r.Protocol, l.RefKind, l.RefNamespace, l.RefValue, r.OriginalThreadID, l.ScopeKind, l.ScopeValue).Scan(&dead)
		if err != nil {
			return err
		}
		if dead {
			return service.ErrRequestContentNotFound
		}
	}
	return nil
}

// rejectDeletedParentCapture 同时锁定直接父轮次和已归组的祖先提问，避免删除与迟到正文并发复活。
func rejectDeletedParentCapture(ctx context.Context, tx *sql.Tx, rec *service.RequestRecord, link service.RequestRecordLink) error {
	cte := parentIdentityCTE(`SELECT $4::text,$5::text,1`, "$1", "$2", "$3")
	rows, err := tx.QueryContext(ctx, cte+` SELECT t.deleted_at IS NOT NULL OR (t.expires_at IS NOT NULL AND t.expires_at<=clock_timestamp()) FROM request_turns t WHERE t.user_id=$1 AND t.api_key_id=$2 AND t.protocol=$3 AND EXISTS(SELECT 1 FROM parent_identities pi WHERE (t.external_thread_id=pi.thread_id AND t.external_turn_id=pi.turn_id) OR EXISTS(SELECT 1 FROM request_records p WHERE p.turn_id=t.id AND p.user_id=$1 AND p.api_key_id=$2 AND p.protocol=$3 AND p.original_thread_id=pi.thread_id AND p.original_turn_id=pi.turn_id)) ORDER BY t.id FOR SHARE`, rec.UserID, rec.APIKeyID, rec.Protocol, link.ScopeValue, link.RefValue)
	if err != nil {
		return err
	}
	for rows.Next() {
		var dead bool
		if err = rows.Scan(&dead); err != nil {
			rows.Close()
			return err
		}
		if dead {
			rows.Close()
			return service.ErrRequestContentNotFound
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var dead bool
	err = tx.QueryRowContext(ctx, cte+` SELECT EXISTS(SELECT 1 FROM parent_identities pi WHERE `+deletedParentIdentityPredicate("$1", "$2", "$3", true)+`)`, rec.UserID, rec.APIKeyID, rec.Protocol, link.ScopeValue, link.RefValue).Scan(&dead)
	if err != nil {
		return err
	}
	if dead {
		return service.ErrRequestContentNotFound
	}
	return nil
}

func persistTurnFacts(ctx context.Context, tx *sql.Tx, id int64, rec *service.RequestRecord, finish bool) error {
	role := rec.CallRole
	if role == "" {
		role = "root"
	}
	state := rec.AssociationState
	if state != "conflict" {
		state = "pending"
	}
	evidence := rec.CompletionEvidence
	if evidence == "" {
		evidence = "none"
	}
	delivery := rec.DeliveryState
	if delivery == "" {
		delivery = "unknown"
	}
	phases := rec.ObservedPhases
	if phases == nil {
		phases = []string{}
	}
	raw, _ := json.Marshal(phases)
	_, err := tx.ExecContext(ctx, `UPDATE request_records SET original_thread_id=COALESCE(original_thread_id,$2),original_turn_id=COALESCE(original_turn_id,$3),identity_source=COALESCE(identity_source,$4),client_message_id=COALESCE(client_message_id,$5),client_response_id=COALESCE($6,client_response_id),previous_response_id=COALESCE(previous_response_id,$7),request_kind=COALESCE(request_kind,$8),call_role=$9,ws_connection_id=COALESCE(ws_connection_id,$10::uuid),ws_turn_sequence=COALESCE(ws_turn_sequence,$11),association_state=CASE WHEN association_state='linked' THEN 'linked' WHEN association_state='conflict' THEN 'conflict' ELSE $12 END,association_reason=COALESCE($13,association_reason),completion_evidence=$14,protocol_stop_reason=$15,delivery_state=$16,observed_phases=$17::jsonb,data_version=data_version+1,aggregate_retry_after=NULL,aggregate_waiting_since=NULL,schema_version=2 WHERE id=$1`, id, rec.OriginalThreadID, rec.OriginalTurnID, rec.IdentitySource, rec.ClientMessageID, rec.ClientResponseID, rec.PreviousResponseID, rec.RequestKind, role, rec.WSConnectionID, rec.WSTurnSequence, state, rec.AssociationReason, evidence, rec.ProtocolStopReason, delivery, string(raw))
	if err != nil {
		return err
	}
	links := append([]service.RequestRecordLink{}, rec.Links...)
	if rec.ClientResponseID != nil {
		links = append(links, service.RequestRecordLink{RefKind: "response", RefRole: "produced", RefNamespace: "client", RefValue: *rec.ClientResponseID})
	}
	if rec.PreviousResponseID != nil {
		links = append(links, service.RequestRecordLink{RefKind: "response", RefRole: "consumed", RefNamespace: "client", RefValue: *rec.PreviousResponseID})
	}
	for _, l := range links {
		if l.RefValue == "" {
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO request_record_links(record_id,user_id,api_key_id,protocol,ref_kind,ref_role,ref_namespace,ref_value,scope_kind,scope_value,relation_state,retry_after,resolve_deadline) SELECT id,user_id,api_key_id,protocol,$2,$3,$4,$5,$6,$7,'pending',NOW(),started_at+INTERVAL '24 hours' FROM request_records WHERE id=$1 ON CONFLICT(record_id,ref_kind,ref_role,ref_namespace,ref_value) DO NOTHING`, id, l.RefKind, l.RefRole, l.RefNamespace, l.RefValue, l.ScopeKind, l.ScopeValue)
		if err != nil {
			return err
		}
		if l.RefRole == "produced" {
			if err = wakeReferenceConsumers(ctx, tx, rec.UserID, rec.APIKeyID, rec.Protocol, l.RefKind, l.RefNamespace, l.RefValue); err != nil {
				return err
			}
		}
	}
	return nil
}

func tombstoneRecords(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_record_contents WHERE record_id=ANY($1)`, pq.Array(ids)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE request_records SET deleted_at=COALESCE(deleted_at,NOW()),purge_after=COALESCE(purge_after,NOW()+INTERVAL '7 days'),user_name='',api_key_name='',account_name=NULL,group_name=NULL,metadata='{}'::jsonb,aggregate_retry_after=NULL,aggregate_waiting_since=NULL,aggregated_version=data_version,updated_at=NOW() WHERE id=ANY($1)`, pq.Array(ids))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE request_record_links SET relation_state='expired',issue_code='source_deleted',retry_after=NULL,updated_at=NOW() WHERE record_id=ANY($1)`, pq.Array(ids))
	return err
}

func (r *requestContentRepository) cleanupTurnsAndRecords(ctx context.Context, limit int) (int64, error) {
	if limit < 1 || limit > 1000 {
		limit = 500
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 先标记父提问不可读，正文分批清理时全部入口仍受父状态保护。
	if _, err = tx.ExecContext(ctx, `WITH due AS (SELECT id FROM request_turns WHERE deleted_at IS NULL AND expires_at<=NOW() ORDER BY expires_at,id LIMIT $1 FOR UPDATE SKIP LOCKED) UPDATE request_turns t SET deleted_at=NOW(),purge_after=NOW()+INTERVAL '7 days',input_record_id=NULL,final_record_id=NULL,aggregate_version=aggregate_version+1 FROM due WHERE t.id=due.id`, limit); err != nil {
		return 0, err
	}
	// 嵌套父身份失效时，辅助调用自身所属的提问可能仍可见。与归组一样先锁父提问，
	// 再锁调用，繁忙的提问留给下一批，避免清理正文与登记汇总分开提交。
	rows, err := tx.QueryContext(ctx, `WITH due AS MATERIALIZED (
		SELECT r.id,r.turn_id,r.xmin AS row_version FROM request_records r WHERE r.deleted_at IS NULL AND (
			(r.turn_id IS NULL AND r.expires_at<=NOW())
			OR EXISTS(SELECT 1 FROM request_turns t WHERE t.id=r.turn_id AND t.deleted_at IS NOT NULL)
			OR `+deletedParentTurnExists("r", false)+`
		) ORDER BY r.id LIMIT $1
	), parents AS MATERIALIZED (
		SELECT t.id,(`+turnVisible("t")+`) AS visible FROM request_turns t
		WHERE t.id IN (SELECT turn_id FROM due) ORDER BY t.id FOR UPDATE SKIP LOCKED
	)
	SELECT r.id,CASE WHEN p.visible THEN p.id END AS active_turn_id FROM due d
	JOIN request_records r ON r.id=d.id LEFT JOIN parents p ON p.id=d.turn_id
	WHERE r.xmin=d.row_version
	  AND (d.turn_id IS NULL OR p.id IS NOT NULL)
	ORDER BY r.id FOR UPDATE OF r SKIP LOCKED`, limit)
	if err != nil {
		return 0, err
	}
	ids := []int64{}
	removedAuxiliary := make(map[int64][]int64)
	for rows.Next() {
		var id int64
		var activeTurn sql.NullInt64
		if err = rows.Scan(&id, &activeTurn); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		if activeTurn.Valid {
			removedAuxiliary[activeTurn.Int64] = append(removedAuxiliary[activeTurn.Int64], id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if err = tombstoneRecords(ctx, tx, ids); err != nil {
		return 0, err
	}
	for turnID, removed := range removedAuxiliary {
		if err = queueInvalidatedTurn(ctx, tx, turnID, removed, true); err != nil {
			return 0, err
		}
	}
	// 先移除已过保护期的关联引用再清除最小标记；仍有合法待办时不物理删除。
	if _, err = tx.ExecContext(ctx, `WITH due AS (SELECT r.id FROM request_records r WHERE r.deleted_at IS NOT NULL AND r.purge_after<=NOW() AND NOT EXISTS(SELECT 1 FROM request_record_links l WHERE l.target_record_id=r.id AND l.relation_state='pending' AND l.resolve_deadline>NOW()) ORDER BY r.id LIMIT $1 FOR UPDATE SKIP LOCKED) DELETE FROM request_records r USING due WHERE r.id=due.id`, limit); err != nil {
		return 0, err
	}
	// 根引用ON DELETE SET NULL不会影响仍存在的turn_id；父标记只在子标记全部清理后移除。
	if _, err = tx.ExecContext(ctx, `DELETE FROM request_turns t WHERE t.deleted_at IS NOT NULL AND t.purge_after<=NOW() AND NOT EXISTS(SELECT 1 FROM request_records r WHERE r.turn_id=t.id)`); err != nil {
		return 0, err
	}
	return int64(len(ids)), tx.Commit()
}

func (r *requestContentRepository) UpdateTurnRetention(ctx context.Context, id, admin int64, in service.RequestContentRetentionUpdate) (*service.RequestTurn, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	turn, err := scanTurn(tx.QueryRowContext(ctx, `SELECT `+turnJSON("t")+` FROM request_turns t WHERE id=$1 AND `+turnVisible("t")+` FOR UPDATE`, id))
	if err != nil {
		return nil, err
	}
	if in.Version == nil || turn.RetentionVersion != *in.Version {
		return nil, service.ErrRequestContentConflict
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, err
	}
	if turn.ExpiresAt != nil && !turn.ExpiresAt.After(now) {
		return nil, service.ErrRequestContentNotFound
	}
	expiry, source, err := service.ResolveRequestContentRetention(&service.RequestRecord{StartedAt: turn.StartedAt, DefaultRetentionDays: turn.DefaultRetentionDays}, in, now)
	if err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT id FROM request_records WHERE turn_id=$1 ORDER BY id FOR UPDATE`, id); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE request_records SET expires_at=$2,updated_at=NOW() WHERE turn_id=$1 AND deleted_at IS NULL`, id, expiry); err != nil {
		return nil, err
	}
	turn, err = scanTurn(tx.QueryRowContext(ctx, `UPDATE request_turns t SET expires_at=$2,retention_source=$3,retention_version=retention_version+1,retention_updated_by=$4,updated_at=NOW() WHERE id=$1 RETURNING `+turnJSON("t"), id, expiry, source, admin))
	if err != nil {
		return nil, err
	}
	turn, err = scanTurn(tx.QueryRowContext(ctx, `SELECT `+turnJSON("t")+` || `+turnRootJSON()+` FROM request_turns t LEFT JOIN request_records r ON r.id=t.root_record_id WHERE t.id=$1`, id))
	if err != nil {
		return nil, err
	}
	return turn, tx.Commit()
}
func (r *requestContentRepository) DeleteTurn(ctx context.Context, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked int64
	if err = tx.QueryRowContext(ctx, `SELECT id FROM request_turns t WHERE id=$1 AND `+turnVisible("t")+` FOR UPDATE`, id).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrRequestContentNotFound
		}
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM request_records WHERE turn_id=$1 ORDER BY id FOR UPDATE`, id)
	if err != nil {
		return err
	}
	ids := []int64{}
	for rows.Next() {
		var child int64
		if err = rows.Scan(&child); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, child)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if err = tombstoneRecords(ctx, tx, ids); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE request_turns SET deleted_at=NOW(),purge_after=NOW()+INTERVAL '7 days',input_record_id=NULL,final_record_id=NULL,aggregate_version=aggregate_version+1,updated_at=NOW() WHERE id=$1`, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func wakeReferenceConsumers(ctx context.Context, tx *sql.Tx, user, key int64, protocol, kind, namespace, value string) error {
	_, err := tx.ExecContext(ctx, `UPDATE request_record_links SET relation_state='pending',retry_after=NOW(),updated_at=NOW() WHERE user_id=$1 AND api_key_id=$2 AND protocol=$3 AND ref_kind=$4 AND ref_namespace=$5 AND ref_value=$6 AND ref_role='consumed' AND resolve_deadline>NOW()`, user, key, protocol, kind, namespace, value)
	return err
}
