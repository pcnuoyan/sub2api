package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"
)

// turnSummarySQL 在库内汇总提问状态，只把一行统计值和可见回复候选 ID 传回应用。
// 辅助调用只参与总数、工具去重和最后事件时间，不能覆盖主回复或阻塞其完成。
// 统计信息滞后时，普通连接可能对每条调用扫描整个工具索引。用 OFFSET 0 保留按调用 ID 的参数化查找。
const turnSummarySQL = `WITH calls AS MATERIALIZED (
 SELECT id, call_role, call_role <> 'auxiliary' AS is_main,
        COALESCE(completed_at,started_at) AS event_at,
        request_state, capture_state, association_state, completion_evidence, delivery_state,
        CASE WHEN request_state IN ('failed','interrupted') THEN request_state
             WHEN metadata->>'output_state'='tool_only' THEN 'waiting_tool' END AS fallback
 FROM request_records
 WHERE turn_id=$1 AND deleted_at IS NULL
), stats AS (
 SELECT COUNT(*) AS calls_total, COALESCE(MAX(event_at),clock_timestamp()) AS last_event,
        COUNT(*) FILTER (WHERE is_main) AS main_count,
        COUNT(*) FILTER (WHERE is_main AND request_state='in_progress')>0 AS running,
        COUNT(*) FILTER (WHERE is_main AND association_state<>'linked')>0 AS conflict,
        CASE WHEN COUNT(*) FILTER (WHERE is_main AND capture_state<>'complete')=0 THEN 'complete'
             WHEN COUNT(*) FILTER (WHERE is_main AND capture_state IN ('partial','failed','unsupported'))>0 THEN 'partial'
             ELSE 'pending' END AS capture
 FROM calls
), tools AS (
 SELECT BOOL_OR(c.is_main) AS main_tool
 FROM calls c CROSS JOIN LATERAL (
   SELECT ref_namespace,ref_value,scope_kind,scope_value FROM request_record_links
   WHERE record_id=c.id AND ref_kind='tool_call' AND ref_role='produced'
   OFFSET 0
 ) l
 GROUP BY l.ref_namespace,l.ref_value,COALESCE(l.scope_kind,''),COALESCE(l.scope_value,'')
), tool_stats AS (
 SELECT COUNT(*) AS tools_total, COUNT(*) FILTER (WHERE main_tool) AS main_tools FROM tools
)
SELECT s.calls_total,t.tools_total,s.last_event,s.capture,s.running,s.main_count>1,
       s.conflict OR EXISTS (
         SELECT 1 FROM calls c WHERE c.call_role='continuation' AND EXISTS (
           SELECT 1 FROM request_record_links l WHERE l.record_id=c.id AND l.ref_role='consumed'
             AND l.relation_state IN ('pending','conflict','expired') OFFSET 0
         )
       ),
       COALESCE((SELECT fallback FROM calls WHERE is_main AND fallback IS NOT NULL ORDER BY id DESC LIMIT 1),'unknown'),
       ARRAY(
         SELECT c.id FROM calls c
         WHERE c.is_main AND c.request_state='completed' AND c.delivery_state='written'
           AND (c.completion_evidence IN ('final_phase','protocol_end')
                OR (c.completion_evidence='single_response' AND s.main_count=1 AND t.main_tools=0))
           AND EXISTS (SELECT 1 FROM request_record_contents p WHERE p.record_id=c.id AND p.direction='output' OFFSET 0)
       )
FROM stats s CROSS JOIN tool_stats t`

// turnWinnerSQL 只沿同一提问内有效的已解析引用回溯，最多 256 层，按 ID 和深度去重。
// 先验证候选覆盖关系，再从其他主调用经辅助中继反查候选是否已被取代。
// 只有一个主调用时跳过后继检查，避免逐条展开同一提问下的大量辅助分支。
const turnWinnerSQL = `WITH sources AS NOT MATERIALIZED (
 SELECT l.record_id AS child_id,p.id AS parent_id,p.call_role AS parent_role
 FROM request_record_links l JOIN request_records p ON p.id=l.target_record_id
 WHERE l.ref_role='consumed' AND l.relation_state='resolved'
   AND p.turn_id=$1 AND p.deleted_at IS NULL AND p.association_state='linked'
)
SELECT r.id,r.completed_at,r.completion_evidence,
 COALESCE(r.completed_at < (SELECT started_at FROM request_turns WHERE id=$1),FALSE),
 CASE WHEN $3::boolean THEN (
   WITH RECURSIVE upstream(id,depth) AS (
     SELECT c.id,0 FROM request_records c
     WHERE c.turn_id=$1 AND c.call_role<>'auxiliary' AND c.id<>r.id
       AND c.deleted_at IS NULL AND c.association_state='linked'
     UNION
     SELECT s.parent_id,u.depth+1
     FROM upstream u JOIN sources s ON s.child_id=u.id
     WHERE u.depth<256 AND u.id<>r.id AND (s.parent_role='auxiliary' OR s.parent_id=r.id)
   )
   SELECT CASE WHEN EXISTS (SELECT 1 FROM upstream WHERE id=r.id) THEN TRUE
               WHEN EXISTS (SELECT 1 FROM upstream WHERE depth=256) THEN NULL
               ELSE FALSE END
 ) ELSE FALSE END
FROM request_records r
WHERE r.turn_id=$1 AND r.id=ANY($2::bigint[]) AND (
 cardinality($2::bigint[])=1 OR (
   WITH RECURSIVE ancestors(id,depth) AS (
     SELECT r.id,0
     UNION
     SELECT s.parent_id,a.depth+1
     FROM ancestors a JOIN sources s ON s.child_id=a.id
     WHERE a.depth<256
   )
   SELECT COUNT(DISTINCT id)=cardinality($2::bigint[]) FROM ancestors WHERE id=ANY($2::bigint[])
 )
)
ORDER BY r.id LIMIT 1`

// recomputeTurn 在持有父提问行锁的事务中统一计算结果并清除待汇总标记。
// 状态无结论时保留最后一条明确的失败、中断或待工具状态，最终文本只按协议证据选择。
func recomputeTurn(ctx context.Context, tx *sql.Tx, id int64) error {
	var calls, tools int64
	var last time.Time
	var state, capture string
	var running, multipleMain, blocked bool
	var candidates pq.Int64Array
	err := tx.QueryRowContext(ctx, turnSummarySQL, id).Scan(
		&calls, &tools, &last, &capture, &running, &multipleMain, &blocked, &state, &candidates,
	)
	if err != nil {
		return err
	}

	issue, evidence := "", "none"
	var final *int64
	var completed *time.Time
	switch {
	case blocked:
		state, issue = "unknown", "association_unconfirmed"
	case running:
		state = "in_progress"
	case len(candidates) > 0:
		var beforeRoot bool
		var superseded sql.NullBool
		err := tx.QueryRowContext(ctx, turnWinnerSQL, id, candidates, multipleMain).Scan(&final, &completed, &evidence, &beforeRoot, &superseded)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			state, issue = "unknown", "multiple_final_candidates"
		case err != nil:
			return err
		case !superseded.Valid:
			// 回溯遇到超长链或循环，不能把未找到后继当成当前候选已是最终回复。
			state, issue = "unknown", "association_unconfirmed"
			final, completed, evidence = nil, nil, "none"
		case superseded.Bool:
			state, issue = "unknown", "final_superseded"
			final, completed, evidence = nil, nil, "none"
		case beforeRoot:
			// 乱序落库或时钟差异不能产生负耗时，也不能让同一提问持续违反时间约束。
			state, issue = "unknown", "final_time_conflict"
			final, completed, evidence = nil, nil, "none"
		default:
			state = "completed"
		}
	}

	_, err = tx.ExecContext(ctx, `UPDATE request_turns
 SET execution_state=$2,capture_state=$3,completion_evidence=$4,issue_code=NULLIF($5,''),
     final_record_id=$6,completed_at=$7,call_count=$8,tool_call_count=$9,last_event_at=$10,
     aggregate_version=aggregate_version+1,recompute_pending_at=NULL,recompute_waiting_since=NULL,updated_at=NOW()
 WHERE id=$1 AND deleted_at IS NULL`, id, state, capture, evidence, issue, final, completed, calls, tools, last)
	return err
}
