package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type requestContentRepository struct{ db *sql.DB }

func NewRequestContentRepository(db *sql.DB) service.RequestContentRepository {
	return &requestContentRepository{db: db}
}

func (r *requestContentRepository) GetConfig(ctx context.Context) (service.RequestContentConfig, error) {
	var raw string
	err := r.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, service.RequestContentConfigKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return service.DefaultRequestContentConfig(), nil
	}
	if err != nil {
		return service.RequestContentConfig{}, err
	}
	var config service.RequestContentConfig
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil || fields["version"] == nil || fields["enabled"] == nil || fields["retention_days"] == nil || string(fields["version"]) == "null" || string(fields["enabled"]) == "null" {
		return config, service.ErrRequestContentInvalid
	}
	if err = json.Unmarshal([]byte(raw), &config); err != nil {
		return config, err
	}
	if fields["max_text_bytes"] == nil {
		config.MaxTextBytes = service.DefaultRequestContentMaxTextBytes
	} else if string(fields["max_text_bytes"]) == "null" {
		return config, service.ErrRequestContentInvalid
	}
	return config, service.ValidateRequestContentConfig(config)
}
func (r *requestContentRepository) SetConfig(ctx context.Context, c service.RequestContentConfig) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES($1,$2,NOW()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_at=EXCLUDED.updated_at`, service.RequestContentConfigKey, string(raw))
	return err
}

// recordJSON 只读取元数据，将 BIGINT 转成 JSON 字符串避免浏览器精度丢失。
func recordJSON(alias string) string {
	return "to_jsonb(" + alias + ") || jsonb_build_object('id'," + alias + ".id::text,'user_id'," + alias + ".user_id::text,'api_key_id'," + alias + ".api_key_id::text,'account_id'," + alias + ".account_id::text,'group_id'," + alias + ".group_id::text,'usage_log_id'," + alias + ".usage_log_id::text,'retention_updated_by'," + alias + ".retention_updated_by::text,'turn_id'," + alias + ".turn_id::text)"
}
func scanRecord(row interface{ Scan(...any) error }) (*service.RequestRecord, error) {
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrRequestContentNotFound
		}
		return nil, err
	}
	var rec service.RequestRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// recordMetadataJSON 编码已由服务白名单过滤的状态，并保证空状态仍为 JSON 对象。
func recordMetadataJSON(metadata map[string]any) (string, error) {
	if metadata == nil {
		return "{}", nil
	}
	raw, err := json.Marshal(metadata)
	if err != nil || len(raw) > 4096 {
		return "", service.ErrRequestContentInvalid
	}
	return string(raw), nil
}
func (r *requestContentRepository) Begin(ctx context.Context, rec *service.RequestRecord, parts []service.RequestContentPart) (int64, error) {
	metadata, err := recordMetadataJSON(rec.Metadata)
	if err != nil {
		return 0, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err = rejectDeletedCapture(ctx, tx, rec); err != nil {
		return 0, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO request_records(capture_id,request_id,client_request_id,upstream_response_id,user_id,api_key_id,account_id,group_id,user_name,api_key_name,account_name,group_name,usage_log_id,usage_log_created_at,session_id,session_source,requested_model,upstream_model,requested_reasoning_effort,reasoning_effort,protocol,endpoint,transport,stream,request_state,capture_state,started_at,default_retention_days,retention_source,expires_at,schema_version,metadata)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,'in_progress','pending',$25,$26,'default',$27,1,$28::jsonb)
 ON CONFLICT(capture_id) DO NOTHING RETURNING id`, rec.CaptureID, rec.RequestID, rec.ClientRequestID, rec.UpstreamResponseID, rec.UserID, rec.APIKeyID, rec.AccountID, rec.GroupID, rec.UserName, rec.APIKeyName, rec.AccountName, rec.GroupName, rec.UsageLogID, rec.UsageLogCreatedAt, rec.SessionID, rec.SessionSource, rec.RequestedModel, rec.UpstreamModel, rec.RequestedReasoningEffort, rec.ReasoningEffort, rec.Protocol, rec.Endpoint, rec.Transport, rec.Stream, rec.StartedAt, rec.DefaultRetentionDays, rec.ExpiresAt, metadata).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		var existing int64
		err = tx.QueryRowContext(ctx, `SELECT id FROM request_records r WHERE capture_id=$1 AND `+recordVisible("r"), rec.CaptureID).Scan(&existing)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, service.ErrRequestContentNotFound
		}
		if err != nil {
			return 0, err
		}
		return existing, tx.Commit()
	}
	if err != nil {
		return 0, err
	}
	if err = persistTurnFacts(ctx, tx, id, rec, false); err != nil {
		return 0, err
	}
	if err = insertContentParts(ctx, tx, id, "input", parts); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}
func insertContentParts(ctx context.Context, tx *sql.Tx, id int64, direction string, parts []service.RequestContentPart) error {
	for _, p := range parts {
		// metadata 不接受任意透传对象；当前采集协议不需要正文外扩展。
		_, err := tx.ExecContext(ctx, `INSERT INTO request_record_contents(record_id,direction,part_index,content_type,text_content,observed_chars,observed_bytes,is_truncated,output_phase) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(record_id,direction,part_index) DO NOTHING`, id, direction, p.PartIndex, p.ContentType, p.TextContent, p.ObservedChars, p.ObservedBytes, p.IsTruncated, p.OutputPhase)
		if err != nil {
			return err
		}
	}
	return nil
}
func (r *requestContentRepository) Finish(ctx context.Context, id int64, rec *service.RequestRecord, parts []service.RequestContentPart) error {
	metadata, err := recordMetadataJSON(rec.Metadata)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	existing, err := lockContentRecord(ctx, tx, id)
	if err != nil {
		return err
	}
	if existing.RequestState != "in_progress" {
		return tx.Commit()
	}
	if err = rejectDeletedCapture(ctx, tx, existing); err != nil {
		return err
	}
	if rec.AccountID != nil && rec.AccountName == nil {
		var name string
		nameErr := tx.QueryRowContext(ctx, `SELECT name FROM accounts WHERE id=$1`, *rec.AccountID).Scan(&name)
		if nameErr == nil {
			rec.AccountName = &name
		} else if !errors.Is(nameErr, sql.ErrNoRows) {
			return nameErr
		}
	}
	if err = insertContentParts(ctx, tx, id, "output", parts); err != nil {
		return err
	}
	if err = persistTurnFacts(ctx, tx, id, rec, true); err != nil {
		return err
	}
	// 终态更新不回写期限字段，防止覆盖管理员在请求执行期间修改的策略。
	result, err := tx.ExecContext(ctx, `UPDATE request_records SET account_id=COALESCE($2,account_id),account_name=COALESCE($3,account_name),upstream_response_id=COALESCE($4,upstream_response_id),upstream_model=COALESCE($5,upstream_model),reasoning_effort=COALESCE($6,reasoning_effort),usage_log_id=COALESCE($7,usage_log_id),usage_log_created_at=COALESCE($8,usage_log_created_at),request_state=$9,capture_state=$10,http_status=$11,error_code=$12,capture_issue_code=$13,completed_at=$14,duration_ms=$15,first_token_ms=$16,stream=$17,metadata=metadata || $18::jsonb,updated_at=NOW() WHERE id=$1 AND (expires_at IS NULL OR expires_at>clock_timestamp())`, id, rec.AccountID, rec.AccountName, rec.UpstreamResponseID, rec.UpstreamModel, rec.ReasoningEffort, rec.UsageLogID, rec.UsageLogCreatedAt, rec.RequestState, rec.CaptureState, rec.HTTPStatus, rec.ErrorCode, rec.CaptureIssueCode, rec.CompletedAt, rec.DurationMS, rec.FirstTokenMS, rec.Stream, metadata)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return service.ErrRequestContentNotFound
	}
	return tx.Commit()
}

func (r *requestContentRepository) Get(ctx context.Context, id int64) (*service.RequestRecord, error) {
	return scanRecord(r.db.QueryRowContext(ctx, `SELECT `+recordJSON("r")+` FROM request_records r WHERE id=$1 AND `+recordVisible("r"), id))
}

type recordCursor struct {
	Time   time.Time `json:"t"`
	ID     int64     `json:"i"`
	Filter string    `json:"f"`
}
type recordPageSnapshot struct {
	MaxID  int64  `json:"max_id"`
	Filter string `json:"f"`
}
type contentCursor struct {
	ID        int64  `json:"i"`
	Direction string `json:"d"`
	Part      int    `json:"p"`
	Offset    int    `json:"o"`
}

func encodeContentCursor(v any) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}
func decodeContentCursor(value string, v any) error {
	if len(value) > 4096 {
		return service.ErrRequestContentInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return service.ErrRequestContentInvalid
	}
	if json.Unmarshal(raw, v) != nil {
		return service.ErrRequestContentInvalid
	}
	return nil
}
func filterFingerprint(f service.RequestContentListFilter) string {
	f.Cursor = ""
	f.Page = 0
	f.Snapshot = ""
	raw, _ := json.Marshal(f)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func escapeContentSearch(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (r *requestContentRepository) List(ctx context.Context, f service.RequestContentListFilter) (*service.RequestContentList, error) {
	if f.PageSize <= 0 || f.Page < 0 || f.Page > 1000000 || f.Page > 0 && f.Cursor != "" || f.Page == 0 && f.Snapshot != "" {
		return nil, service.ErrRequestContentInvalid
	}
	args := []any{}
	conditions := []string{recordVisible("r")}
	bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	if f.Association == "unlinked" {
		conditions = append(conditions, "r.turn_id IS NULL")
	} else if f.Association != "" {
		conditions = append(conditions, "r.association_state="+bind(f.Association))
	}
	if f.History == "new" {
		conditions = append(conditions, "r.association_state<>'historical'")
	} else if f.History == "historical" {
		conditions = append(conditions, "r.association_state='historical'")
	}
	if f.StartedAfter != nil {
		conditions = append(conditions, "r.started_at >= "+bind(*f.StartedAfter))
	}
	if f.StartedBefore != nil {
		conditions = append(conditions, "r.started_at <= "+bind(*f.StartedBefore))
	}
	if f.UserID != nil {
		conditions = append(conditions, "r.user_id = "+bind(*f.UserID))
	}
	if f.Model != "" {
		conditions = append(conditions, "r.requested_model = "+bind(f.Model))
	}
	if f.State != "" {
		conditions = append(conditions, "r.request_state = "+bind(f.State))
	}
	if f.Retention == "permanent" {
		conditions = append(conditions, "r.expires_at IS NULL")
	} else if f.Retention != "" {
		conditions = append(conditions, "r.retention_source = "+bind(f.Retention))
	}
	if f.Search != "" {
		exact := bind(f.Search)
		pattern := bind("%" + escapeContentSearch(f.Search) + "%")
		conditions = append(conditions, "(r.request_id="+exact+" OR r.client_request_id="+exact+" OR r.capture_id::text="+exact+" OR r.user_name ILIKE "+pattern+" OR r.account_name ILIKE "+pattern+")")
	}
	fingerprint := filterFingerprint(f)
	if f.Cursor != "" {
		var c recordCursor
		if err := decodeContentCursor(f.Cursor, &c); err != nil {
			return nil, err
		}
		if c.Filter != fingerprint || c.ID <= 0 || c.Time.IsZero() {
			return nil, service.ErrRequestContentInvalid
		}
		conditions = append(conditions, "(r.started_at,r.id) < ("+bind(c.Time)+","+bind(c.ID)+")")
	}
	result := &service.RequestContentList{Items: []service.RequestRecord{}, PageSize: f.PageSize}
	queryRows := r.db.QueryContext
	var tx *sql.Tx
	var err error
	pageLimit, offset := f.PageSize+1, ""
	if f.Page > 0 {
		snapshot := recordPageSnapshot{}
		if f.Snapshot != "" {
			if err = decodeContentCursor(f.Snapshot, &snapshot); err != nil || snapshot.Filter != fingerprint || snapshot.MaxID < 0 {
				return nil, service.ErrRequestContentInvalid
			}
		} else {
			snapshot.Filter = fingerprint
		}
		// 计数与当前页共用只读快照，后台采集继续写入，不等待管理员翻页。
		tx, err = r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		if f.Snapshot == "" {
			if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM request_records`).Scan(&snapshot.MaxID); err != nil {
				return nil, err
			}
		}
		// 后续页复用最大 ID，避免新请求插入列表顶部导致重复翻页。
		conditions = append(conditions, "r.id <= "+bind(snapshot.MaxID))
		var total int64
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_records r WHERE `+strings.Join(conditions, " AND "), args...).Scan(&total); err != nil {
			return nil, err
		}
		totalPages := total / int64(f.PageSize)
		if total%int64(f.PageSize) != 0 {
			totalPages++
		}
		page := f.Page
		if totalPages == 0 {
			page = 1
		} else if int64(page) > totalPages {
			page = int(totalPages)
		}
		result.Page, result.Total, result.TotalPages = page, &total, &totalPages
		result.Snapshot = encodeContentCursor(snapshot)
		result.HasMore = int64(page) < totalPages
		queryRows, pageLimit = tx.QueryContext, f.PageSize
		offset = ` OFFSET ` + bind(int64(page-1)*int64(f.PageSize))
	}
	limit := bind(pageLimit)
	// 先分页，再读取当页输入预览；统计与跳页均不读取输出正文。
	query := `WITH page_records AS (SELECT r.* FROM request_records r WHERE ` + strings.Join(conditions, " AND ") + ` ORDER BY r.started_at DESC,r.id DESC LIMIT ` + limit + offset + `)
 SELECT ` + recordJSON("r") + `,COALESCE(p.preview,''),COALESCE(p.more,FALSE) FROM page_records r
 LEFT JOIN LATERAL (SELECT string_agg(CASE content_type WHEN 'text' THEN left(text_content,256) ELSE '['||content_type||']' END,E'\n' ORDER BY part_index) AS preview,
 bool_or(stored_chars>256) OR EXISTS(SELECT 1 FROM request_record_contents e WHERE e.record_id=r.id AND e.direction='input' AND e.part_index>(SELECT COALESCE(max(z.part_index),-1) FROM (SELECT part_index FROM request_record_contents WHERE record_id=r.id AND direction='input' ORDER BY part_index LIMIT 4) z)) AS more
 FROM (SELECT content_type,text_content,stored_chars,part_index FROM request_record_contents WHERE record_id=r.id AND direction='input' ORDER BY part_index LIMIT 4) b) p ON TRUE
 ORDER BY r.started_at DESC,r.id DESC`
	rows, err := queryRows(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var preview string
		var more bool
		if err = rows.Scan(&raw, &preview, &more); err != nil {
			return nil, err
		}
		var rec service.RequestRecord
		if err = json.Unmarshal(raw, &rec); err != nil {
			return nil, err
		}
		rec.InputPreview = preview
		rec.InputPreviewHasMore = more
		result.Items = append(result.Items, rec)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if f.Page == 0 && len(result.Items) > f.PageSize {
		result.HasMore = true
		result.Items = result.Items[:f.PageSize]
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeContentCursor(recordCursor{last.StartedAt, last.ID, fingerprint})
	}
	if tx != nil {
		if err = tx.Commit(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (r *requestContentRepository) Contents(ctx context.Context, id int64, direction, cursor string) (*service.RequestContentPage, error) {
	return r.contentsWithPhase(ctx, id, direction, cursor, "")
}

// contentsWithPhase 在数据库分页前筛选阶段，避免最终回复夹带同调用的未知阶段文字。
func (r *requestContentRepository) contentsWithPhase(ctx context.Context, id int64, direction, cursor, phase string) (*service.RequestContentPage, error) {
	c := contentCursor{ID: id, Direction: direction}
	if cursor != "" {
		if err := decodeContentCursor(cursor, &c); err != nil {
			return nil, err
		}
		if c.ID != id || c.Direction != direction || c.Part < 0 || c.Offset < 0 || c.Offset > 16<<20 {
			return nil, service.ErrRequestContentInvalid
		}
	}
	if _, err := r.Get(ctx, id); err != nil {
		return nil, err
	}
	const budget = 32768
	phaseClause := ""
	if phase == "final_answer" {
		phaseClause = " AND c.output_phase='final_answer'"
	} else if phase == "unclassified" {
		phaseClause = " AND (c.output_phase='unclassified' OR c.output_phase IS NULL)"
	} else if phase != "" {
		return nil, service.ErrRequestContentInvalid
	}
	rows, err := r.db.QueryContext(ctx, `SELECT c.id,c.record_id,c.direction,c.part_index,c.content_type,substring(c.text_content FROM (CASE WHEN c.part_index=$3 THEN $4 ELSE 0 END)+1 FOR $5),c.observed_chars,c.observed_bytes,c.stored_chars,c.stored_bytes,c.is_truncated,c.created_at,c.output_phase FROM request_record_contents c JOIN request_records r ON r.id=c.record_id WHERE c.record_id=$1 AND c.direction=$2 AND c.part_index >= $3 AND `+recordVisible("r")+phaseClause+` ORDER BY c.part_index LIMIT 33`, id, direction, c.Part, c.Offset, budget+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := &service.RequestContentPage{Items: []service.RequestContentPart{}}
	remaining := budget
	for rows.Next() {
		var p service.RequestContentPart
		if err = rows.Scan(&p.ID, &p.RecordID, &p.Direction, &p.PartIndex, &p.ContentType, &p.TextContent, &p.ObservedChars, &p.ObservedBytes, &p.StoredChars, &p.StoredBytes, &p.IsTruncated, &p.CreatedAt, &p.OutputPhase); err != nil {
			return nil, err
		}
		p.Metadata = map[string]any{}
		p.TextComplete = true
		if p.PartIndex == c.Part {
			p.TextOffset = c.Offset
		}
		if len(result.Items) >= 32 || remaining == 0 {
			result.HasMore = true
			result.NextCursor = encodeContentCursor(contentCursor{id, direction, p.PartIndex, p.TextOffset})
			break
		}
		if p.TextContent != nil {
			chars := []rune(*p.TextContent)
			if len(chars) > remaining {
				chars = chars[:remaining]
			}
			text := string(chars)
			p.TextContent = &text
			remaining -= len(chars)
			p.TextComplete = int64(p.TextOffset+len(chars)) >= p.StoredChars
		}
		result.Items = append(result.Items, p)
		if !p.TextComplete {
			result.HasMore = true
			result.NextCursor = encodeContentCursor(contentCursor{id, direction, p.PartIndex, p.TextOffset + utf8.RuneCountInString(*p.TextContent)})
			break
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *requestContentRepository) Filters(ctx context.Context) (*service.RequestContentFilters, error) {
	out := &service.RequestContentFilters{Users: []service.RequestContentFilterUser{}, Models: []string{}}
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT ON(user_id) user_id,user_name FROM request_records r WHERE `+recordVisible("r")+` ORDER BY user_id,started_at DESC,id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var user service.RequestContentFilterUser
		if err = rows.Scan(&user.ID, &user.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out.Users = append(out.Users, user)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT DISTINCT requested_model FROM request_records r WHERE requested_model IS NOT NULL AND `+recordVisible("r")+` ORDER BY requested_model LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var model string
		if err = rows.Scan(&model); err != nil {
			return nil, err
		}
		out.Models = append(out.Models, model)
	}
	return out, rows.Err()
}

func (r *requestContentRepository) UpdateRetention(ctx context.Context, id, adminID int64, in service.RequestContentRetentionUpdate) (*service.RequestRecord, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rec, err := lockContentRecord(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if rec.TurnID != nil {
		return nil, &service.RequestTurnManagedError{TurnID: *rec.TurnID}
	}
	if in.Version == nil || rec.RetentionVersion != *in.Version {
		return nil, service.ErrRequestContentConflict
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, err
	}
	// 等待行锁期间可能到期，必须以获得锁后的数据库时间重新核对。
	if rec.ExpiresAt != nil && !rec.ExpiresAt.After(now) {
		return nil, service.ErrRequestContentNotFound
	}
	expiry, source, err := service.ResolveRequestContentRetention(rec, in, now)
	if err != nil {
		return nil, err
	}
	rec, err = scanRecord(tx.QueryRowContext(ctx, `UPDATE request_records AS r SET expires_at=$2,retention_source=$3,retention_version=retention_version+1,retention_updated_by=$4,data_version=CASE WHEN association_state='historical' THEN data_version ELSE data_version+1 END,aggregate_retry_after=NULL,aggregate_waiting_since=NULL,updated_at=NOW() WHERE id=$1 RETURNING `+recordJSON("r"), id, expiry, source, adminID))
	if err != nil {
		return nil, err
	}
	return rec, tx.Commit()
}
func (r *requestContentRepository) Delete(ctx context.Context, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rec, err := lockContentRecord(ctx, tx, id)
	if err != nil {
		return err
	}
	if rec.TurnID != nil {
		return &service.RequestTurnManagedError{TurnID: *rec.TurnID}
	}
	if err = tombstoneRecords(ctx, tx, []int64{id}); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *requestContentRepository) Cleanup(ctx context.Context, limit int) (int64, error) {
	return r.cleanupTurnsAndRecords(ctx, limit)
}

var _ service.RequestContentRepository = (*requestContentRepository)(nil)
