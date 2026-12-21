package vector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/readability"
)

const (
	embeddingBatchSize     = 16
	reindexPageSize        = 64
	maxEmbeddingRunes      = 2000
	maxResponseBytes       = 16 << 20
	embeddingHTTPTimeout   = 45 * time.Second
	observedDimsSettingKey = "embedding_observed_dims"
)

// ErrNotConfigured indicates vector search is disabled or missing provider configuration.
var ErrNotConfigured = errors.New("向量服务未启用或配置不完整")

// Config holds the active OpenAI-compatible embedding provider settings.
type Config struct {
	Enabled    bool   `json:"enabled"`
	BaseURL    string `json:"base_url"`
	Model      string `json:"model"`
	APIKey     string `json:"-"`
	Dimensions int    `json:"dimensions,omitempty"`
}

// IsReady reports whether the config is enabled and has required URL and model.
func (c Config) IsReady() bool {
	return c.Enabled && strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// TestResult summarizes an admin embedding provider connectivity check.
type TestResult struct {
	OK         bool   `json:"ok"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
	LatencyMs  int64  `json:"latency_ms"`
}

// JobStatus tracks per-user background vector indexing progress.
type JobStatus struct {
	Running    bool   `json:"running"`
	Model      string `json:"model,omitempty"`
	Total      int    `json:"total"`
	Processed  int    `json:"processed"`
	Succeeded  int    `json:"succeeded"`
	Failed     int    `json:"failed"`
	Skipped    int    `json:"skipped"`
	LastError  string `json:"last_error,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// Service coordinates OpenAI-compatible embedding API calls, semantic search, and background reindexing.
type Service struct {
	store      *db.Store
	httpClient *http.Client
	baseCtx    context.Context
	wg         sync.WaitGroup
	jobsMu     sync.Mutex
	jobs       map[int64]*JobStatus
}

// NewService creates a vector Service backed by store.
func NewService(store *db.Store, baseCtx context.Context) *Service {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return &Service{
		store: store,
		httpClient: &http.Client{
			Timeout: embeddingHTTPTimeout,
			// Disallow redirects on POST /embeddings so Authorization headers cannot be forwarded to another host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		baseCtx: baseCtx,
		jobs:    make(map[int64]*JobStatus),
	}
}

// Wait blocks until any running background reindex goroutines finish.
func (s *Service) Wait() {
	s.wg.Wait()
}

// LoadConfig reads the global embedding configuration from the database.
func (s *Service) LoadConfig(ctx context.Context) Config {
	dims, _ := strconv.Atoi(strings.TrimSpace(s.store.GetSetting(ctx, "embedding_dimensions")))
	if dims < 0 || dims > 4096 {
		dims = 0
	}
	return Config{
		Enabled:    s.store.GetSetting(ctx, "embedding_enabled") == "true",
		BaseURL:    strings.TrimSpace(s.store.GetSetting(ctx, "embedding_base_url")),
		Model:      strings.TrimSpace(s.store.GetSetting(ctx, "embedding_model")),
		APIKey:     strings.TrimSpace(s.store.GetSetting(ctx, "embedding_api_key")),
		Dimensions: dims,
	}
}

// IsReady reports whether vector embeddings are enabled and minimally configured.
func (s *Service) IsReady(ctx context.Context) bool {
	return s.LoadConfig(ctx).IsReady()
}

func observedDimsPrefix(baseURL, model string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/") + "|" + strings.TrimSpace(model) + ":"
}

// EffectiveDimensions returns the explicitly configured dimension, or the provider's observed default dimension when cfg.Dimensions == 0.
func (s *Service) EffectiveDimensions(ctx context.Context, cfg Config) int {
	if cfg.Dimensions > 0 {
		return cfg.Dimensions
	}
	prefix := observedDimsPrefix(cfg.BaseURL, cfg.Model)
	raw := strings.TrimSpace(s.store.GetSetting(ctx, observedDimsSettingKey))
	if !strings.HasPrefix(raw, prefix) {
		return 0
	}
	dims, err := strconv.Atoi(strings.TrimPrefix(raw, prefix))
	if err != nil || dims <= 0 || dims > 4096 {
		return 0
	}
	return dims
}

func (s *Service) recordObservedDims(ctx context.Context, cfg Config, dims int) {
	if cfg.Dimensions > 0 || dims <= 0 || dims > 4096 {
		return
	}
	val := fmt.Sprintf("%s%d", observedDimsPrefix(cfg.BaseURL, cfg.Model), dims)
	if s.store.GetSetting(ctx, observedDimsSettingKey) == val {
		return
	}
	_ = s.store.SetInternalSetting(ctx, observedDimsSettingKey, val)
}

// NormalizeEmbeddingsURL resolves an OpenAI-compatible base URL to its /embeddings endpoint while preserving query parameters.
func NormalizeEmbeddingsURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("embedding_base_url 不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("embedding_base_url 须为合法的 http:// 或 https:// 地址")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return "", errors.New("embedding_base_url 须为合法的 http:// 或 https:// 地址")
	}
	u.Scheme = scheme
	cleanPath := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(strings.ToLower(cleanPath), "/embeddings") {
		u.Path = cleanPath + "/embeddings"
	} else {
		u.Path = cleanPath
	}
	return u.String(), nil
}

// EmbedTexts requests embeddings for texts from an OpenAI-compatible /embeddings endpoint.
func (s *Service) EmbedTexts(ctx context.Context, cfg Config, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	endpoint, err := NormalizeEmbeddingsURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("embedding_model 不能为空")
	}

	payload := map[string]any{
		"model": model,
		"input": texts,
	}
	if cfg.Dimensions > 0 {
		payload["dimensions"] = cfg.Dimensions
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey := strings.TrimSpace(cfg.APIKey); apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 Embedding 服务失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 Embedding 响应失败: %w", err)
	}
	if int64(len(respBytes)) > maxResponseBytes {
		return nil, errors.New("Embedding 响应体积超过上限")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errBody struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(respBytes, &errBody) == nil && strings.TrimSpace(errBody.Error.Message) != "" {
			return nil, fmt.Errorf("Embedding API 返回 HTTP %d: %s", resp.StatusCode, truncateRunes(strings.TrimSpace(errBody.Error.Message), 200))
		}
		return nil, fmt.Errorf("Embedding API 返回 HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Embedding 响应失败: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("Embedding 返回条数不匹配: got %d want %d", len(parsed.Data), len(texts))
	}

	out := make([][]float32, len(texts))
	dims := 0
	for i, item := range parsed.Data {
		idx := item.Index
		if idx < 0 || idx >= len(texts) {
			idx = i
		}
		if len(item.Embedding) == 0 {
			return nil, fmt.Errorf("Embedding 第 %d 项向量为空", idx)
		}
		if dims == 0 {
			dims = len(item.Embedding)
		} else if len(item.Embedding) != dims {
			return nil, fmt.Errorf("Embedding 维度不一致: %d vs %d", len(item.Embedding), dims)
		}
		out[idx] = item.Embedding
	}
	for i, v := range out {
		if len(v) == 0 {
			return nil, fmt.Errorf("Embedding 缺失第 %d 项", i)
		}
	}
	if len(out) > 0 && len(out[0]) > 0 {
		s.recordObservedDims(ctx, cfg, len(out[0]))
	}
	return out, nil
}

// TestConnection verifies an Embedding provider config by embedding a short probe phrase.
func (s *Service) TestConnection(ctx context.Context, cfg Config) (*TestResult, error) {
	start := time.Now()
	vecs, err := s.EmbedTexts(ctx, cfg, []string{"FeedWeir embedding connectivity test"})
	if err != nil {
		return nil, err
	}
	if len(vecs) != 1 || len(vecs[0]) == 0 {
		return nil, errors.New("Embedding 服务未返回有效向量")
	}
	if _, err := db.NormalizeFloat32(vecs[0]); err != nil {
		return nil, err
	}
	return &TestResult{
		OK:         true,
		Model:      strings.TrimSpace(cfg.Model),
		Dimensions: len(vecs[0]),
		LatencyMs:  time.Since(start).Milliseconds(),
	}, nil
}

// BuildEntryEmbeddingInput constructs the bounded plain text and SHA-256 hash used to embed an article.
func BuildEntryEmbeddingInput(e db.EntryForEmbedding) (string, string) {
	htmlBody := e.ContentHTML
	if e.HasFulltext && strings.TrimSpace(e.FulltextHTML) != "" {
		htmlBody = e.FulltextHTML
	}
	plain := strings.TrimSpace(readability.ExtractPlainText(htmlBody))
	if plain == "" {
		plain = strings.TrimSpace(e.Summary)
	}
	var b strings.Builder
	if t := strings.TrimSpace(e.Title); t != "" {
		b.WriteString(t)
		b.WriteByte('\n')
	}
	if f := strings.TrimSpace(e.FeedTitle); f != "" {
		b.WriteString("来源: ")
		b.WriteString(f)
		b.WriteByte('\n')
	}
	if s := strings.TrimSpace(e.Summary); s != "" && s != plain {
		b.WriteString(truncateRunes(s, 300))
		b.WriteByte('\n')
	}
	if plain != "" {
		b.WriteString(plain)
	}
	text := truncateRunes(strings.TrimSpace(b.String()), maxEmbeddingRunes)
	if text == "" {
		text = fmt.Sprintf("article #%d", e.ID)
	}
	sum := sha256.Sum256([]byte(text))
	return text, hex.EncodeToString(sum[:])
}

// SearchEntries embeds query and returns semantically similar entries owned by userID.
func (s *Service) SearchEntries(ctx context.Context, userID int64, query string, limit int) ([]db.SimilarEntry, string, error) {
	cfg := s.LoadConfig(ctx)
	if !cfg.IsReady() {
		return nil, "", ErrNotConfigured
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []db.SimilarEntry{}, cfg.Model, nil
	}
	vecs, err := s.EmbedTexts(ctx, cfg, []string{truncateRunes(q, 1000)})
	if err != nil {
		return nil, cfg.Model, err
	}
	results, err := s.store.SearchSimilarEmbeddings(ctx, userID, cfg.Model, vecs[0], 0, limit, 0.15)
	if err != nil {
		return nil, cfg.Model, err
	}
	return results, cfg.Model, nil
}

// FindSimilarEntries returns entries owned by userID semantically similar to entryID.
// If entryID does not yet have an embedding for the active model, it embeds and caches entryID on demand.
func (s *Service) FindSimilarEntries(ctx context.Context, userID, entryID int64, limit int) ([]db.SimilarEntry, string, error) {
	cfg := s.LoadConfig(ctx)
	if !cfg.IsReady() {
		return nil, "", ErrNotConfigured
	}
	entry, err := s.store.GetEntryForUser(ctx, userID, entryID)
	if err != nil {
		return nil, cfg.Model, err
	}
	if entry == nil {
		return nil, cfg.Model, sql.ErrNoRows
	}

	effectiveDims := s.EffectiveDimensions(ctx, cfg)
	vec, _, found, err := s.store.GetEntryEmbedding(ctx, userID, entryID, cfg.Model, effectiveDims)
	if err != nil {
		return nil, cfg.Model, err
	}
	if !found {
		text, hash := BuildEntryEmbeddingInput(db.EntryForEmbedding{
			ID:           entry.ID,
			UserID:       userID,
			Title:        entry.Title,
			FeedTitle:    entry.FeedTitle,
			Summary:      entry.Summary,
			ContentHTML:  entry.ContentHTML,
			FulltextHTML: entry.FulltextHTML,
			HasFulltext:  entry.HasFulltext,
		})
		vecs, embErr := s.EmbedTexts(ctx, cfg, []string{text})
		if embErr != nil {
			return nil, cfg.Model, embErr
		}
		if saveErr := s.store.UpsertEntryEmbedding(ctx, userID, entryID, cfg.Model, hash, vecs[0]); saveErr != nil {
			return nil, cfg.Model, saveErr
		}
		vec = vecs[0]
	}

	results, err := s.store.SearchSimilarEmbeddings(ctx, userID, cfg.Model, vec, entryID, limit, 0.20)
	if err != nil {
		return nil, cfg.Model, err
	}
	return results, cfg.Model, nil
}

// GetUserJobStatus returns the latest background indexing status snapshot for userID.
func (s *Service) GetUserJobStatus(userID int64) JobStatus {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	if st, ok := s.jobs[userID]; ok && st != nil {
		return *st
	}
	return JobStatus{}
}

// StartUserReindex launches a single-flight background embedding backfill job for userID.
// When force is true and limit <= 0, all user entries are rebuilt across bounded cursor pages.
func (s *Service) StartUserReindex(ctx context.Context, userID int64, limit int, force bool) (bool, JobStatus, error) {
	cfg := s.LoadConfig(ctx)
	if !cfg.IsReady() {
		return false, JobStatus{}, ErrNotConfigured
	}
	if limit < 0 {
		limit = 0
	}
	if !force && limit == 0 {
		limit = 500
	}
	if limit > 50000 {
		limit = 50000
	}

	s.jobsMu.Lock()
	if existing, ok := s.jobs[userID]; ok && existing.Running {
		snap := *existing
		s.jobsMu.Unlock()
		return false, snap, nil
	}
	job := &JobStatus{
		Running:   true,
		Model:     cfg.Model,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.jobs[userID] = job
	snap := *job
	s.jobsMu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runUserReindex(userID, cfg, limit, force)
	}()

	return true, snap, nil
}

func (s *Service) runUserReindex(userID int64, cfg Config, limit int, force bool) {
	applog.L("vector").Info("vector reindex started",
		"user_id", userID,
		"model", cfg.Model,
		"limit", limit,
		"force", force,
	)

	updateJob := func(fn func(j *JobStatus)) {
		s.jobsMu.Lock()
		if st, ok := s.jobs[userID]; ok && st != nil {
			fn(st)
		}
		s.jobsMu.Unlock()
	}

	defer func() {
		updateJob(func(j *JobStatus) {
			j.Running = false
			j.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		})
	}()

	effectiveDims := s.EffectiveDimensions(s.baseCtx, cfg)
	if effectiveDims == 0 && !force {
		if existingStats, sErr := s.store.GetVectorStatsForUser(s.baseCtx, userID, cfg.Model, 0); sErr == nil && existingStats != nil && existingStats.IndexedEntries > 0 {
			// Probe provider default dimension so switching dimensions from an explicit value back to 0 detects mismatched vectors.
			probeVecs, pErr := s.EmbedTexts(s.baseCtx, cfg, []string{"FeedWeir dimension probe"})
			if pErr != nil {
				errMsg := applog.RedactError(pErr)
				applog.L("vector").Warn("vector reindex dimension probe failed", "user_id", userID, "model", cfg.Model, "error", errMsg)
				updateJob(func(j *JobStatus) { j.LastError = errMsg })
				return
			}
			if len(probeVecs) > 0 {
				effectiveDims = len(probeVecs[0])
			}
		}
	}

	totalCount, err := s.store.CountEntriesNeedingEmbedding(s.baseCtx, userID, cfg.Model, effectiveDims, force)
	if err != nil {
		errMsg := applog.RedactError(err)
		applog.L("vector").Error("vector reindex count failed", "user_id", userID, "error", errMsg)
		updateJob(func(j *JobStatus) { j.LastError = errMsg })
		return
	}
	if limit > 0 && totalCount > limit {
		totalCount = limit
	}

	updateJob(func(j *JobStatus) { j.Total = totalCount })
	if totalCount == 0 {
		applog.L("vector").Info("vector reindex finished: nothing to embed", "user_id", userID, "model", cfg.Model)
		return
	}

	type pendingItem struct {
		entryID int64
		text    string
		hash    string
	}
	batch := make([]pendingItem, 0, embeddingBatchSize)

	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		texts := make([]string, len(batch))
		for i, item := range batch {
			texts[i] = item.text
		}
		vecs, embErr := s.EmbedTexts(s.baseCtx, cfg, texts)
		if embErr != nil {
			errMsg := applog.RedactError(embErr)
			applog.L("vector").Warn("vector reindex batch failed",
				"user_id", userID,
				"model", cfg.Model,
				"batch_size", len(batch),
				"error", errMsg,
			)
			updateJob(func(j *JobStatus) {
				j.Processed += len(batch)
				j.Failed += len(batch)
				j.LastError = errMsg
			})
			batch = batch[:0]
			return
		}
		if effectiveDims == 0 && len(vecs) > 0 && len(vecs[0]) > 0 {
			effectiveDims = len(vecs[0])
		}
		var okCnt, failCnt int
		var lastErr string
		for i, item := range batch {
			if saveErr := s.store.UpsertEntryEmbedding(s.baseCtx, userID, item.entryID, cfg.Model, item.hash, vecs[i]); saveErr != nil {
				failCnt++
				lastErr = applog.RedactError(saveErr)
			} else {
				okCnt++
			}
		}
		updateJob(func(j *JobStatus) {
			j.Processed += len(batch)
			j.Succeeded += okCnt
			j.Failed += failCnt
			if lastErr != "" {
				j.LastError = lastErr
			}
		})
		batch = batch[:0]
	}

	var afterID int64
	scanned := 0
	for {
		if s.baseCtx.Err() != nil {
			updateJob(func(j *JobStatus) { j.LastError = "服务正在关闭，索引任务已中断" })
			return
		}
		pageLimit := reindexPageSize
		if limit > 0 {
			remaining := limit - scanned
			if remaining <= 0 {
				break
			}
			if remaining < pageLimit {
				pageLimit = remaining
			}
		}
		page, qErr := s.store.ListEntriesNeedingEmbeddingPage(s.baseCtx, userID, cfg.Model, effectiveDims, afterID, pageLimit, force)
		if qErr != nil {
			errMsg := applog.RedactError(qErr)
			applog.L("vector").Error("vector reindex page query failed", "user_id", userID, "after_id", afterID, "error", errMsg)
			updateJob(func(j *JobStatus) { j.LastError = errMsg })
			break
		}
		if len(page) == 0 {
			break
		}
		for _, cand := range page {
			afterID = cand.ID
			scanned++
			if s.baseCtx.Err() != nil {
				updateJob(func(j *JobStatus) { j.LastError = "服务正在关闭，索引任务已中断" })
				return
			}
			text, hash := BuildEntryEmbeddingInput(cand)
			if !force && cand.ExistingHash != "" && cand.ExistingHash == hash && (effectiveDims <= 0 || cand.ExistingDims == effectiveDims) {
				_ = s.store.TouchEntryEmbeddingTimestamp(s.baseCtx, userID, cand.ID, cfg.Model)
				updateJob(func(j *JobStatus) {
					j.Processed++
					j.Skipped++
				})
				continue
			}
			batch = append(batch, pendingItem{entryID: cand.ID, text: text, hash: hash})
			if len(batch) >= embeddingBatchSize {
				flushBatch()
			}
		}
		if len(page) < pageLimit {
			break
		}
	}
	flushBatch()

	snap := s.GetUserJobStatus(userID)
	applog.L("vector").Info("vector reindex completed",
		"user_id", userID,
		"model", cfg.Model,
		"total", snap.Total,
		"succeeded", snap.Succeeded,
		"failed", snap.Failed,
		"skipped", snap.Skipped,
	)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
