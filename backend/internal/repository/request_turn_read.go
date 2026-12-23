package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func turnJSON(a string) string {
	return `to_jsonb(` + a + `) || jsonb_build_object('id',` + a + `.id::text,'user_id',` + a + `.user_id::text,'api_key_id',` + a + `.api_key_id::text,'root_record_id',` + a + `.root_record_id::text,'input_record_id',` + a + `.input_record_id::text,'final_record_id',` + a + `.final_record_id::text,'retention_updated_by',` + a + `.retention_updated_by::text)`
}
func turnRootJSON() string {
	return `jsonb_build_object('user_name',COALESCE(r.user_name,''),'api_key_name',COALESCE(r.api_key_name,''),'requested_model',r.requested_model,'requested_reasoning_effort',r.requested_reasoning_effort)`
}
func scanTurn(row interface{ Scan(...any) error }) (*service.RequestTurn, error) {
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrRequestContentNotFound
		}
		return nil, err
	}
	var out service.RequestTurn
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
func (r *requestContentRepository) GetTurn(ctx context.Context, id int64) (*service.RequestTurn, error) {
	return scanTurn(r.db.QueryRowContext(ctx, `SELECT `+turnJSON("t")+` || `+turnRootJSON()+` FROM request_turns t LEFT JOIN request_records r ON r.id=t.root_record_id WHERE t.id=$1 AND `+turnVisible("t"), id))
}

func (r *requestContentRepository) ListTurns(ctx context.Context, f service.RequestContentListFilter) (*service.RequestTurnList, error) {
	if f.Page < 1 || f.Page > 1000000 || f.PageSize < 1 || f.PageSize > 100 {
		return nil, service.ErrRequestContentInvalid
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	args := []any{}
	bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	conditions := []string{turnVisible("t")}
	if f.StartedAfter != nil {
		conditions = append(conditions, "t.started_at>="+bind(*f.StartedAfter))
	}
	if f.StartedBefore != nil {
		conditions = append(conditions, "t.started_at<="+bind(*f.StartedBefore))
	}
	if f.UserID != nil {
		conditions = append(conditions, "t.user_id="+bind(*f.UserID))
	}
	if f.Model != "" {
		conditions = append(conditions, "r.requested_model="+bind(f.Model))
	}
	if f.State != "" {
		conditions = append(conditions, "t.execution_state="+bind(f.State))
	}
	if f.Retention == "permanent" {
		conditions = append(conditions, "t.expires_at IS NULL")
	} else if f.Retention != "" {
		conditions = append(conditions, "t.retention_source="+bind(f.Retention))
	}
	if f.Search != "" {
		exact := bind(f.Search)
		pattern := bind("%" + escapeContentSearch(f.Search) + "%")
		conditions = append(conditions, "(t.turn_uid::text="+exact+" OR r.capture_id::text="+exact+" OR r.request_id="+exact+" OR r.client_request_id="+exact+" OR r.user_name ILIKE "+pattern+" OR r.api_key_name ILIKE "+pattern+")")
	}
	fingerprint := filterFingerprint(f)
	snapshot := recordPageSnapshot{Filter: fingerprint}
	if f.Snapshot != "" {
		if err = decodeContentCursor(f.Snapshot, &snapshot); err != nil || snapshot.Filter != fingerprint || snapshot.MaxID < 0 {
			return nil, service.ErrRequestContentInvalid
		}
	} else {
		if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM request_turns`).Scan(&snapshot.MaxID); err != nil {
			return nil, err
		}
	}
	conditions = append(conditions, "t.id<="+bind(snapshot.MaxID))
	where := strings.Join(conditions, " AND ")
	out := &service.RequestTurnList{Items: []service.RequestTurn{}, Page: f.Page, PageSize: f.PageSize, Snapshot: encodeContentCursor(snapshot)}
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_turns t LEFT JOIN request_records r ON r.id=t.root_record_id WHERE `+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	out.TotalPages = (out.Total + int64(f.PageSize) - 1) / int64(f.PageSize)
	if out.TotalPages == 0 {
		out.Page = 1
	} else if int64(out.Page) > out.TotalPages {
		out.Page = int(out.TotalPages)
	}
	limit := bind(f.PageSize)
	offset := bind(int64(out.Page-1) * int64(f.PageSize))
	rows, err := tx.QueryContext(ctx, `WITH page_turns AS (SELECT t.* FROM request_turns t LEFT JOIN request_records r ON r.id=t.root_record_id WHERE `+where+` ORDER BY t.started_at DESC,t.id DESC LIMIT `+limit+` OFFSET `+offset+`) SELECT `+turnJSON("t")+` || `+turnRootJSON()+` || jsonb_build_object('input_preview',COALESCE(p.preview,''),'input_preview_has_more',COALESCE(p.more,FALSE)) FROM page_turns t LEFT JOIN request_records r ON r.id=t.root_record_id LEFT JOIN LATERAL (SELECT string_agg(CASE content_type WHEN 'text' THEN left(text_content,256) ELSE '['||content_type||']' END,E'\n' ORDER BY part_index) preview,bool_or(stored_chars>256) OR EXISTS(SELECT 1 FROM request_record_contents e WHERE e.record_id=t.input_record_id AND e.direction='input' AND e.part_index>3) more FROM (SELECT content_type,text_content,stored_chars,part_index FROM request_record_contents WHERE record_id=t.input_record_id AND direction='input' ORDER BY part_index LIMIT 4) x) p ON TRUE ORDER BY t.started_at DESC,t.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		turn, e := scanTurn(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out.Items = append(out.Items, *turn)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

type turnContentCursor struct {
	TurnID        int64  `json:"t"`
	Version       int64  `json:"v"`
	RecordID      int64  `json:"r"`
	RecordVersion int64  `json:"rv"`
	Direction     string `json:"d"`
	Inner         string `json:"c"`
	Phase         string `json:"p"`
}
type turnCandidateCursor struct {
	TurnID  int64 `json:"t"`
	Version int64 `json:"v"`
	LastID  int64 `json:"i"`
}

func (r *requestContentRepository) TurnOutputCandidates(ctx context.Context, id int64, cursor string) (*service.RequestTurnOutputCandidatePage, error) {
	turn, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	c := turnCandidateCursor{TurnID: id, Version: turn.AggregateVersion}
	if cursor != "" {
		if err = decodeContentCursor(cursor, &c); err != nil {
			return nil, err
		}
		if c.TurnID != id || c.LastID < 0 {
			return nil, service.ErrRequestContentInvalid
		}
		if c.Version != turn.AggregateVersion {
			return nil, service.ErrRequestTurnContentChanged
		}
	}
	rows, err := r.db.QueryContext(ctx, `SELECT r.id,r.completion_evidence,r.request_state,r.completed_at,CASE WHEN EXISTS(SELECT 1 FROM request_record_contents f WHERE f.record_id=r.id AND f.direction='output' AND f.output_phase='final_answer') THEN 'final_answer' ELSE 'unclassified' END FROM request_records r
		WHERE r.turn_id=$1 AND r.id>$2 AND r.call_role<>'auxiliary' AND r.association_state='linked' AND `+recordVisible("r")+`
		AND EXISTS(SELECT 1 FROM request_record_contents c WHERE c.record_id=r.id AND c.direction='output') ORDER BY r.id LIMIT 21`, id, c.LastID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &service.RequestTurnOutputCandidatePage{Items: []service.RequestTurnOutputCandidate{}}
	for rows.Next() {
		var item service.RequestTurnOutputCandidate
		if err = rows.Scan(&item.RecordID, &item.Evidence, &item.RequestState, &item.CompletedAt, &item.Phase); err != nil {
			return nil, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out.Items) > 20 {
		out.HasMore = true
		out.Items = out.Items[:20]
		c.LastID = out.Items[19].RecordID
		out.NextCursor = encodeContentCursor(c)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	after, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	if after.AggregateVersion != turn.AggregateVersion {
		return nil, service.ErrRequestTurnContentChanged
	}
	return out, nil
}

func (r *requestContentRepository) TurnContents(ctx context.Context, id int64, direction string, recordID int64, cursor string) (*service.RequestTurnSourceContent, error) {
	if direction != "input" && direction != "output" {
		return nil, service.ErrRequestContentInvalid
	}
	turn, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	if direction == "input" {
		if turn.InputRecordID == nil {
			return nil, service.ErrRequestContentNotFound
		}
		if recordID != 0 && recordID != *turn.InputRecordID {
			return nil, service.ErrRequestContentInvalid
		}
		recordID = *turn.InputRecordID
	} else if recordID == 0 {
		if turn.FinalRecordID == nil {
			return nil, service.ErrRequestContentInvalid
		}
		recordID = *turn.FinalRecordID
	}
	rec, err := r.Get(ctx, recordID)
	if err != nil {
		return nil, err
	}
	if rec.TurnID == nil || *rec.TurnID != id || direction == "output" && (rec.CallRole == "auxiliary" || rec.AssociationState != "linked") {
		return nil, service.ErrRequestContentNotFound
	}
	phase := "input"
	if direction == "output" {
		var hasFinal bool
		err = r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM request_record_contents WHERE record_id=$1 AND direction='output' AND output_phase='final_answer')`, recordID).Scan(&hasFinal)
		if err != nil {
			return nil, err
		}
		phase = "unclassified"
		if hasFinal {
			phase = "final_answer"
		}
	}
	c := turnContentCursor{TurnID: id, Version: turn.AggregateVersion, RecordID: recordID, RecordVersion: rec.DataVersion, Direction: direction, Phase: phase}
	if cursor != "" {
		if err = decodeContentCursor(cursor, &c); err != nil {
			return nil, err
		}
		if c.TurnID != id || c.RecordID != recordID || c.Direction != direction {
			return nil, service.ErrRequestContentInvalid
		}
		if c.Version != turn.AggregateVersion || c.RecordVersion != rec.DataVersion || c.Phase != phase {
			return nil, service.ErrRequestTurnContentChanged
		}
	}
	filterPhase := phase
	if direction == "input" {
		filterPhase = ""
	}
	page, err := r.contentsWithPhase(ctx, recordID, direction, c.Inner, filterPhase)
	if err != nil {
		return nil, err
	}
	if page.NextCursor != "" {
		c.Inner = page.NextCursor
		page.NextCursor = encodeContentCursor(c)
	}
	after, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	latest, err := r.Get(ctx, recordID)
	if err != nil {
		return nil, err
	}
	if after.AggregateVersion != turn.AggregateVersion || latest.DataVersion != rec.DataVersion {
		return nil, service.ErrRequestTurnContentChanged
	}
	return &service.RequestTurnSourceContent{RecordID: recordID, Phase: phase, Evidence: rec.CompletionEvidence, Page: page}, nil
}

func (r *requestContentRepository) TurnDetail(ctx context.Context, id int64) (*service.RequestTurnDetail, error) {
	turn, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &service.RequestTurnDetail{Turn: turn, ContentVersion: turn.AggregateVersion, OutputCandidates: []service.RequestTurnOutputCandidate{}}
	if turn.InputRecordID != nil {
		out.Input, err = r.TurnContents(ctx, id, "input", *turn.InputRecordID, "")
		if err != nil {
			return nil, err
		}
	}
	candidates, err := r.TurnOutputCandidates(ctx, id, "")
	if err != nil {
		return nil, err
	}
	out.OutputCandidates = candidates.Items
	out.OutputCandidatesNextCursor = candidates.NextCursor
	out.OutputCandidatesHasMore = candidates.HasMore
	if turn.FinalRecordID != nil {
		out.FinalOutput, err = r.TurnContents(ctx, id, "output", *turn.FinalRecordID, "")
		if err != nil {
			return nil, err
		}
	} else if len(candidates.Items) == 1 && !candidates.HasMore {
		out.UnconfirmedOutput, err = r.TurnContents(ctx, id, "output", candidates.Items[0].RecordID, "")
		if err != nil {
			return nil, err
		}
	}
	if out.FinalOutput != nil || out.UnconfirmedOutput != nil {
		out.OutputCandidates = []service.RequestTurnOutputCandidate{}
		out.OutputCandidatesNextCursor = ""
		out.OutputCandidatesHasMore = false
	}
	after, err := r.GetTurn(ctx, id)
	if err != nil {
		return nil, err
	}
	if after.AggregateVersion != turn.AggregateVersion {
		return nil, service.ErrRequestTurnContentChanged
	}
	return out, nil
}

func (r *requestContentRepository) TurnCalls(ctx context.Context, id int64, page, size int) (*service.RequestContentList, error) {
	if _, err := r.GetTurn(ctx, id); err != nil {
		return nil, err
	}
	if page < 1 || size < 1 || size > 100 {
		return nil, service.ErrRequestContentInvalid
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var total int64
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_records r WHERE turn_id=$1 AND `+recordVisible("r"), id).Scan(&total); err != nil {
		return nil, err
	}
	pages := (total + int64(size) - 1) / int64(size)
	if pages == 0 {
		page = 1
	} else if int64(page) > pages {
		page = int(pages)
	}
	out := &service.RequestContentList{Items: []service.RequestRecord{}, Page: page, PageSize: size, Total: &total, TotalPages: &pages, HasMore: int64(page) < pages}
	rows, err := tx.QueryContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE turn_id=$1 AND `+recordVisible("r")+` ORDER BY started_at,id LIMIT $2 OFFSET $3`, id, size, (page-1)*size)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		rec, e := scanRecord(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		out.Items = append(out.Items, *rec)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
func (r *requestContentRepository) TurnFilters(ctx context.Context) (*service.RequestContentFilters, error) {
	out := &service.RequestContentFilters{Users: []service.RequestContentFilterUser{}, Models: []string{}}
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT ON(t.user_id) t.user_id,r.user_name FROM request_turns t JOIN request_records r ON r.id=t.root_record_id WHERE `+turnVisible("t")+` ORDER BY t.user_id,t.started_at DESC,t.id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u service.RequestContentFilterUser
		if err = rows.Scan(&u.ID, &u.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out.Users = append(out.Users, u)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT DISTINCT r.requested_model FROM request_turns t JOIN request_records r ON r.id=t.root_record_id WHERE `+turnVisible("t")+` AND r.requested_model IS NOT NULL ORDER BY r.requested_model LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m string
		if err = rows.Scan(&m); err != nil {
			return nil, err
		}
		out.Models = append(out.Models, m)
	}
	return out, rows.Err()
}

var _ service.RequestTurnRepository = (*requestContentRepository)(nil)
