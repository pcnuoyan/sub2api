package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

type requestContentTestRepo struct {
	RequestContentRepository
	mu            sync.Mutex
	config        RequestContentConfig
	begin         []RequestRecord
	finish        []RequestRecord
	inputs        [][]RequestContentPart
	outputs       [][]RequestContentPart
	beginErr      error
	gate          chan struct{}
	cleanupCalls  int
	cleanupCounts []int64
}

func (r *requestContentTestRepo) GetConfig(context.Context) (RequestContentConfig, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.config, nil
}
func (r *requestContentTestRepo) SetConfig(_ context.Context, c RequestContentConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config = c
	return nil
}
func (r *requestContentTestRepo) Begin(ctx context.Context, rec *RequestRecord, p []RequestContentPart) (int64, error) {
	if r.gate != nil {
		select {
		case <-r.gate:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.begin = append(r.begin, *rec)
	r.inputs = append(r.inputs, p)
	return 1, r.beginErr
}
func (r *requestContentTestRepo) Finish(_ context.Context, _ int64, rec *RequestRecord, p []RequestContentPart) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finish = append(r.finish, *rec)
	r.outputs = append(r.outputs, p)
	return nil
}
func (r *requestContentTestRepo) Cleanup(context.Context, int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanupCalls++
	if len(r.cleanupCounts) == 0 {
		return 0, nil
	}
	n := r.cleanupCounts[0]
	r.cleanupCounts = r.cleanupCounts[1:]
	return n, nil
}

func TestRequestContentCaptureSnapshotAndFinalOnce(t *testing.T) {
	c := DefaultRequestContentConfig()
	c.Enabled = true
	repo := &requestContentTestRepo{config: c}
	s := NewRequestContentService(repo)
	defer s.Stop()
	start := time.Now().UTC()
	input := "本轮输入"
	output := "最终回复"
	h := s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 2, UserName: "用户", APIKeyName: "工作", StartedAt: start}, []RequestContentPart{{ContentType: "text", TextContent: &input}})
	require.NotNil(t, h)
	c.Enabled = false
	days := 90
	c.RetentionDays = &days
	require.NoError(t, s.SetConfig(context.Background(), c))
	require.Nil(t, s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 2}, nil))
	end := start.Add(time.Second)
	require.True(t, s.FinishCapture(h, RequestRecord{RequestState: "completed", CaptureState: "complete", CompletedAt: &end}, []RequestContentPart{{ContentType: "text", TextContent: &output}}))
	require.False(t, s.FinishCapture(h, RequestRecord{}, nil))
	s.Stop()
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Len(t, repo.begin, 1)
	require.Len(t, repo.finish, 1)
	require.Equal(t, 30, *repo.begin[0].DefaultRetentionDays)
	require.Equal(t, start.Add(30*24*time.Hour), *repo.begin[0].ExpiresAt)
	require.Equal(t, input, *repo.inputs[0][0].TextContent)
	require.Equal(t, output, *repo.outputs[0][0].TextContent)
}

func TestRequestContentCaptureDropsWithoutBlocking(t *testing.T) {
	c := DefaultRequestContentConfig()
	c.Enabled = true
	gate := make(chan struct{})
	repo := &requestContentTestRepo{config: c, gate: gate}
	s := NewRequestContentService(repo)
	defer s.Stop()
	for i := 0; i < 180; i++ {
		s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 1}, nil)
	}
	require.Positive(t, s.Stats()["dropped"])
	close(gate)
	s.Stop()
	require.Nil(t, s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 1}, nil))
}

func TestRequestContentFailedBeginDoesNotRecreate(t *testing.T) {
	c := DefaultRequestContentConfig()
	c.Enabled = true
	repo := &requestContentTestRepo{config: c, beginErr: errors.New("db unavailable")}
	s := NewRequestContentService(repo)
	h := s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 1}, nil)
	require.NotNil(t, h)
	s.FinishCapture(h, RequestRecord{RequestState: "unknown"}, nil)
	s.Stop()
	require.Len(t, repo.begin, 1)
	require.Empty(t, repo.finish)
	require.EqualValues(t, 1, s.Stats()["write_failed"])
}

func TestRequestContentPartsBudgetAndMediaPrivacy(t *testing.T) {
	text := strings.Repeat("中", 10)
	secret := "https://secret/image?token=secret"
	parts, size, truncated := normalizeContentParts([]RequestContentPart{{ContentType: "text", TextContent: &text, Metadata: map[string]any{"reasoning": "secret"}}, {ContentType: "image", TextContent: &secret}, {ContentType: "reasoning", TextContent: &secret}}, "input", 8)
	require.True(t, truncated)
	require.EqualValues(t, 6, size)
	require.Len(t, parts, 2)
	require.Equal(t, "中中", *parts[0].TextContent)
	require.True(t, utf8.ValidString(*parts[0].TextContent))
	require.Empty(t, parts[0].Metadata)
	require.Nil(t, parts[1].TextContent)
}

func TestRequestContentSanitizesInvalidDatabaseText(t *testing.T) {
	c := DefaultRequestContentConfig()
	c.Enabled = true
	repo := &requestContentTestRepo{config: c}
	s := NewRequestContentService(repo)
	defer s.Stop()
	input := "保留\x00中文\xff"
	h := s.BeginCapture(RequestRecord{UserID: 1, APIKeyID: 1, UserName: "用\x00户"}, []RequestContentPart{{ContentType: "text", TextContent: &input}})
	require.NotNil(t, h)
	require.True(t, s.FinishCapture(h, RequestRecord{RequestState: "completed", CaptureState: "complete"}, nil))
	s.Stop()
	require.Equal(t, "用户", repo.begin[0].UserName)
	require.Equal(t, "保留中文", *repo.inputs[0][0].TextContent)
	require.False(t, repo.inputs[0][0].IsTruncated)
	require.Equal(t, "partial", repo.finish[0].CaptureState)
	require.Equal(t, "content_sanitized", *repo.finish[0].CaptureIssueCode)
}

func TestRequestContentConfigSnapshotIsIndependent(t *testing.T) {
	c := DefaultRequestContentConfig()
	repo := &requestContentTestRepo{config: c}
	s := NewRequestContentService(repo)
	defer s.Stop()
	require.NoError(t, s.SetConfig(context.Background(), c))
	*c.RetentionDays = 99
	require.Equal(t, 30, *s.SnapshotConfig().RetentionDays)
	copy := s.SnapshotConfig()
	*copy.RetentionDays = 90
	require.Equal(t, 30, *s.SnapshotConfig().RetentionDays)
}

func TestRequestContentCleanupDrainsMultipleBatches(t *testing.T) {
	repo := &requestContentTestRepo{config: DefaultRequestContentConfig(), cleanupCounts: []int64{500, 500, 24}}
	s := NewRequestContentService(repo)
	defer s.Stop()
	s.cleanupExpired()
	require.Equal(t, 3, repo.cleanupCalls)
}

func TestRequestContentRetentionUsesOriginalSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	days := 30
	rec := &RequestRecord{StartedAt: now.Add(-7 * 24 * time.Hour), DefaultRetentionDays: &days}
	expiry, source, err := ResolveRequestContentRetention(rec, RequestContentRetentionUpdate{Mode: "default"}, now)
	require.NoError(t, err)
	require.Equal(t, "default", source)
	require.Equal(t, now.Add(23*24*time.Hour), *expiry)
	extra := 7
	expiry, source, err = ResolveRequestContentRetention(rec, RequestContentRetentionUpdate{Mode: "days", Days: &extra}, now)
	require.NoError(t, err)
	require.Equal(t, "override", source)
	require.Equal(t, now.Add(7*24*time.Hour), *expiry)
	expiry, _, err = ResolveRequestContentRetention(rec, RequestContentRetentionUpdate{Mode: "permanent"}, now)
	require.NoError(t, err)
	require.Nil(t, expiry)
	rec.StartedAt = now.Add(-40 * 24 * time.Hour)
	_, _, err = ResolveRequestContentRetention(rec, RequestContentRetentionUpdate{Mode: "default"}, now)
	require.ErrorIs(t, err, ErrRequestContentInvalid)
}

func TestRequestContentConfigValidation(t *testing.T) {
	c := DefaultRequestContentConfig()
	require.NoError(t, ValidateRequestContentConfig(c))
	c.RetentionDays = nil
	require.NoError(t, ValidateRequestContentConfig(c))
	zero := 0
	c.RetentionDays = &zero
	require.ErrorIs(t, ValidateRequestContentConfig(c), ErrRequestContentInvalid)
	c = DefaultRequestContentConfig()
	c.MaxTextBytes = 0
	require.Error(t, ValidateRequestContentConfig(c))
}
