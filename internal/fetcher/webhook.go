package fetcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
)

const webhookTimeout = 8 * time.Second

// WebhookEntryPayload carries the entry metadata delivered to rule-triggered webhooks.
type WebhookEntryPayload struct {
	Event       string    `json:"event"`
	RuleName    string    `json:"rule_name"`
	FeedTitle   string    `json:"feed_title"`
	EntryID     int64     `json:"entry_id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Summary     string    `json:"summary"`
	Author      string    `json:"author"`
	PublishedAt time.Time `json:"published_at"`
}

type pendingWebhookDelivery struct {
	target  db.IngestWebhookTarget
	payload WebhookEntryPayload
}

func buildWebhookBody(format string, p WebhookEntryPayload) ([]byte, error) {
	headline := strings.TrimSpace(p.Title)
	if headline == "" {
		headline = "(无标题)"
	}
	header := headline
	if strings.TrimSpace(p.FeedTitle) != "" {
		header = "[" + strings.TrimSpace(p.FeedTitle) + "] " + headline
	}
	bodyText := header
	if strings.TrimSpace(p.Summary) != "" {
		bodyText += "\n" + strings.TrimSpace(p.Summary)
	}
	if strings.TrimSpace(p.URL) != "" {
		bodyText += "\n" + strings.TrimSpace(p.URL)
	}

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "feishu":
		return json.Marshal(map[string]any{
			"msg_type": "text",
			"content": map[string]string{
				"text": bodyText,
			},
		})
	case "bark":
		barkPayload := map[string]string{
			"title": header,
			"body":  strings.TrimSpace(p.Summary),
		}
		if barkPayload["body"] == "" {
			barkPayload["body"] = headline
		}
		if strings.TrimSpace(p.URL) != "" {
			barkPayload["url"] = strings.TrimSpace(p.URL)
		}
		return json.Marshal(barkPayload)
	case "telegram":
		return json.Marshal(map[string]any{
			"text":                     bodyText,
			"disable_web_page_preview": false,
		})
	default:
		return json.Marshal(map[string]any{
			"event":      p.Event,
			"rule_name":  p.RuleName,
			"feed_title": p.FeedTitle,
			"entry": map[string]any{
				"id":           p.EntryID,
				"title":        headline,
				"url":          p.URL,
				"summary":      p.Summary,
				"author":       p.Author,
				"published_at": p.PublishedAt.UTC().Format(time.RFC3339),
			},
		})
	}
}

// SendWebhook delivers a single SSRF-checked webhook notification synchronously.
func (s *Service) SendWebhook(ctx context.Context, rawURL, format string, payload WebhookEntryPayload) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return fmt.Errorf("webhook url is empty")
	}
	if _, err := httputil.ValidateURL(trimmed, s.allowPrivate); err != nil {
		return err
	}
	data, err := buildWebhookBody(format, payload)
	if err != nil {
		return err
	}
	client, err := httputil.NewClient(httputil.ClientOptions{
		Timeout:        webhookTimeout,
		AllowPrivateIP: s.allowPrivate,
	})
	if err != nil {
		return err
	}
	// Do not follow redirects on POST webhooks so request bodies are never converted to GET.
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	reqCtx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, trimmed, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "FeedWeir-Webhook/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

// DispatchWebhooksAsync sends matched rule webhooks in background goroutines tracked by webhookWG.
func (s *Service) DispatchWebhooksAsync(deliveries []pendingWebhookDelivery) {
	if len(deliveries) == 0 {
		return
	}
	s.bgMu.RLock()
	baseCtx := s.bgCtx
	s.bgMu.RUnlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	// Copy slice so caller reuse cannot race with goroutine execution.
	batch := make([]pendingWebhookDelivery, len(deliveries))
	copy(batch, deliveries)

	s.webhookWG.Add(1)
	go func() {
		defer s.webhookWG.Done()
		for _, item := range batch {
			if baseCtx.Err() != nil {
				return
			}
			err := s.SendWebhook(baseCtx, item.target.URL, item.target.Format, item.payload)
			if err != nil {
				applog.L("webhook").Warn("ingest rule webhook delivery failed",
					"rule_id", item.target.RuleID,
					"entry_id", item.payload.EntryID,
					"format", item.target.Format,
					"target_host", applog.RedactURL(item.target.URL),
					"error", applog.RedactError(err),
				)
			} else {
				applog.L("webhook").Info("ingest rule webhook delivered",
					"rule_id", item.target.RuleID,
					"entry_id", item.payload.EntryID,
					"format", item.target.Format,
					"target_host", applog.RedactURL(item.target.URL),
				)
			}
		}
	}()
}
