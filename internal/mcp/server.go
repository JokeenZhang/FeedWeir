package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/readability"
	"github.com/feedweir/feedweir/internal/vector"
	"github.com/feedweir/feedweir/internal/version"
)

const (
	// DefaultProtocolVersion is the MCP Streamable HTTP protocol version advertised by default.
	DefaultProtocolVersion = "2025-03-26"
	serverName             = "FeedWeir"

	defaultEntryMaxChars = 24000
	minEntryMaxChars     = 500
	maxEntryMaxChars     = 100000
)

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// Standard JSON-RPC 2.0 error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// RPCRequest represents a single JSON-RPC 2.0 request or notification message.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCResponse represents a JSON-RPC 2.0 response object.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// ToolAnnotations carries optional MCP tool behavioral hints.
type ToolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

// ToolDefinition describes an MCP tool exposed by tools/list.
type ToolDefinition struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
}

// ToolContent represents a single MCP content block returned by tools/call.
type ToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult represents the MCP tools/call result payload.
type ToolCallResult struct {
	Content []ToolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// Server executes MCP JSON-RPC requests against a FeedWeir db.Store with strict per-user isolation.
type Server struct {
	store            *db.Store
	vector           *vector.Service
	onEntryProtected func(entryID int64)
}

// NewServer constructs an embedded MCP Server backed by store.
func NewServer(store *db.Store) *Server {
	return &Server{store: store}
}

// NewServerWithVector constructs an embedded MCP Server with optional semantic vector search support.
func NewServerWithVector(store *db.Store, vecSvc *vector.Service) *Server {
	return &Server{store: store, vector: vecSvc}
}

// SetOnEntryProtected registers an optional callback invoked after an MCP write tool marks an entry protected (read-later or tagged).
func (s *Server) SetOnEntryProtected(fn func(entryID int64)) {
	s.onEntryProtected = fn
}

// HandleRequest processes a single JSON-RPC 2.0 request for userID.
// For JSON-RPC notifications (empty ID), it returns nil so the HTTP layer can reply with 202 Accepted.
func (s *Server) HandleRequest(ctx context.Context, userID int64, req RPCRequest) *RPCResponse {
	if userID <= 0 {
		return errorResponse(req.ID, CodeInvalidRequest, "unauthenticated request")
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		return errorResponse(req.ID, CodeInvalidRequest, "invalid JSON-RPC 2.0 request")
	}
	isNotification := len(strings.TrimSpace(string(req.ID))) == 0

	switch req.Method {
	case "initialize":
		if isNotification {
			return nil
		}
		return okResponse(req.ID, s.handleInitialize(req.Params))
	case "notifications/initialized", "notifications/cancelled":
		return nil
	case "ping":
		if isNotification {
			return nil
		}
		return okResponse(req.ID, map[string]any{})
	case "tools/list":
		if isNotification {
			return nil
		}
		writeEnabled, err := s.isWriteEnabled(ctx, userID)
		if err != nil {
			applog.L("mcp").Error("check mcp_write_enabled failed",
				"req_id", applog.RequestID(ctx),
				"user_id", userID,
				"error", applog.RedactError(err),
			)
			return errorResponse(req.ID, CodeInternalError, "failed to load MCP permissions")
		}
		vectorReady := s.vector != nil && s.vector.IsReady(ctx)
		return okResponse(req.ID, map[string]any{
			"tools": s.listTools(writeEnabled, vectorReady),
		})
	case "tools/call":
		if isNotification {
			return nil
		}
		return s.handleToolCall(ctx, userID, req.ID, req.Params)
	default:
		if isNotification {
			return nil
		}
		return errorResponse(req.ID, CodeMethodNotFound, fmt.Sprintf("unsupported method: %s", req.Method))
	}
}

func (s *Server) handleInitialize(rawParams json.RawMessage) map[string]any {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 {
		_ = json.Unmarshal(rawParams, &params)
	}
	proto := DefaultProtocolVersion
	switch strings.TrimSpace(params.ProtocolVersion) {
	case "2025-03-26", "2024-11-05":
		proto = strings.TrimSpace(params.ProtocolVersion)
	}
	return map[string]any{
		"protocolVersion": proto,
		"capabilities": map[string]any{
			"tools": map[string]any{
				"listChanged": false,
			},
		},
		"serverInfo": map[string]any{
			"name":    serverName,
			"version": version.NormalizedVersion(),
		},
		"instructions": "FeedWeir (讯堰) personal RSS knowledge base. Use search_entries, get_entry (which returns full article content together with highlights, reading notes, and article links by default), list_feeds, list_annotations, get_entry_links, list_tags, and get_reading_stats to explore the authenticated user's subscriptions, articles, highlights, notes, and bidirectional article links.",
	}
}

func (s *Server) isWriteEnabled(ctx context.Context, userID int64) (bool, error) {
	settings, err := s.store.GetUserSettings(ctx, userID)
	if err != nil {
		return false, err
	}
	return settings["mcp_write_enabled"] == "true", nil
}

func (s *Server) listTools(writeEnabled bool, vectorReady bool) []ToolDefinition {
	readOnly := &ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: false,
		IdempotentHint:  true,
		OpenWorldHint:   false,
	}
	tools := []ToolDefinition{
		{
			Name:        "search_entries",
			Description: "Search or list RSS articles in the user's FeedWeir library by keyword, scope (all/pinned/archived/read_later/feed/folder/tag), unread filter, and pagination.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Optional search keyword matching title, summary, or article content.",
					},
					"scope": map[string]any{
						"type":        "string",
						"enum":        []string{"all", "pinned", "archived", "read_later", "feed", "folder", "tag"},
						"description": "Article scope (default: all).",
					},
					"target_id": map[string]any{
						"type":        "integer",
						"description": "Required when scope is feed, folder, or tag.",
					},
					"only_unread": map[string]any{
						"type":        "boolean",
						"description": "When true, return only unread articles.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum items to return (1-50, default 20).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Pagination offset (default 0).",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "get_entry",
			Description: "Fetch full metadata, clean Markdown or plain-text body, and (by default) the user's highlights, reading notes, and article links for a specific article owned by the user.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"entry_id"},
				"properties": map[string]any{
					"entry_id": map[string]any{
						"type":        "integer",
						"description": "Target article ID.",
					},
					"format": map[string]any{
						"type":        "string",
						"enum":        []string{"markdown", "text"},
						"description": "Body output format (default: markdown).",
					},
					"max_chars": map[string]any{
						"type":        "integer",
						"description": "Maximum character count for body text (500-100000, default 24000).",
					},
					"include_annotations": map[string]any{
						"type":        "boolean",
						"description": "Include the user's highlights and reading notes for this article (default: true).",
					},
					"include_links": map[string]any{
						"type":        "boolean",
						"description": "Include outgoing links and incoming backlinks for this article (default: true).",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "list_feeds",
			Description: "List the user's subscribed RSS feeds with folder name, pinned/archived status, and unread counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"include_archived": map[string]any{
						"type":        "boolean",
						"description": "Include archived feeds (default: false).",
					},
					"folder_id": map[string]any{
						"type":        "integer",
						"description": "Optional folder ID filter.",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "list_annotations",
			Description: "List highlights and reading notes for a specific article (when entry_id is provided) or search across all user annotations.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"entry_id": map[string]any{
						"type":        "integer",
						"description": "Optional article ID to list annotations for that article.",
					},
					"query": map[string]any{
						"type":        "string",
						"description": "Optional keyword to filter annotations when entry_id is omitted.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum annotations to return (1-100, default 30).",
					},
					"offset": map[string]any{
						"type":        "integer",
						"description": "Pagination offset (default 0).",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "get_entry_links",
			Description: "Retrieve outgoing links and incoming backlinks (manual links and @ mentions) for a specific article.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"entry_id"},
				"properties": map[string]any{
					"entry_id": map[string]any{
						"type":        "integer",
						"description": "Target article ID.",
					},
				},
			},
			Annotations: readOnly,
		},
		{
			Name:        "list_tags",
			Description: "List all user tags with associated article counts.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Annotations: readOnly,
		},
		{
			Name:        "get_reading_stats",
			Description: "Return reading library overview statistics for the authenticated user (feeds, entries, unread, read-later, protected, annotations).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Annotations: readOnly,
		},
	}

	if vectorReady {
		tools = append(tools, ToolDefinition{
			Name:        "semantic_search",
			Description: "Perform vector semantic similarity search across the user's indexed RSS articles using natural-language queries.",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"query"},
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "Natural-language question or topic to search semantically.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum items to return (1-30, default 10).",
					},
				},
			},
			Annotations: readOnly,
		})
	}

	if writeEnabled {
		lightWrite := &ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  true,
			OpenWorldHint:   false,
		}
		tools = append(tools,
			ToolDefinition{
				Name:        "save_read_later",
				Description: "Add or remove an article from the user's Read Later list (requires mcp_write_enabled).",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"entry_id"},
					"properties": map[string]any{
						"entry_id": map[string]any{
							"type":        "integer",
							"description": "Target article ID.",
						},
						"read_later": map[string]any{
							"type":        "boolean",
							"description": "True to save to Read Later (default: true), false to remove.",
						},
					},
				},
				Annotations: lightWrite,
			},
			ToolDefinition{
				Name:        "link_entries",
				Description: "Create or update a manual directional link between two articles owned by the user (requires mcp_write_enabled).",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"source_entry_id", "target_entry_id"},
					"properties": map[string]any{
						"source_entry_id": map[string]any{
							"type":        "integer",
							"description": "Source article ID.",
						},
						"target_entry_id": map[string]any{
							"type":        "integer",
							"description": "Target article ID (must differ from source_entry_id).",
						},
						"note": map[string]any{
							"type":        "string",
							"description": "Optional relation note (up to 500 characters).",
						},
					},
				},
				Annotations: lightWrite,
			},
			ToolDefinition{
				Name:        "add_entry_tag",
				Description: "Attach an existing or newly created tag to an article owned by the user (requires mcp_write_enabled).",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"entry_id", "tag_name"},
					"properties": map[string]any{
						"entry_id": map[string]any{
							"type":        "integer",
							"description": "Target article ID.",
						},
						"tag_name": map[string]any{
							"type":        "string",
							"description": "Tag name to attach (created automatically if not yet present).",
						},
						"color": map[string]any{
							"type":        "string",
							"description": "Optional hex color used only when creating a new tag (default: #0ea5e9).",
						},
					},
				},
				Annotations: lightWrite,
			},
		)
	}

	return tools
}

func isWriteTool(name string) bool {
	switch name {
	case "save_read_later", "link_entries", "add_entry_tag":
		return true
	default:
		return false
	}
}

func (s *Server) handleToolCall(ctx context.Context, userID int64, id json.RawMessage, rawParams json.RawMessage) *RPCResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return errorResponse(id, CodeInvalidParams, "invalid tools/call params")
	}
	toolName := strings.TrimSpace(params.Name)
	start := time.Now()

	if isWriteTool(toolName) {
		writeEnabled, err := s.isWriteEnabled(ctx, userID)
		if err != nil {
			applog.L("mcp").Error("check write permission failed",
				"req_id", applog.RequestID(ctx),
				"user_id", userID,
				"tool", toolName,
				"error", applog.RedactError(err),
			)
			return errorResponse(id, CodeInternalError, "failed to verify MCP write permission")
		}
		if !writeEnabled {
			applog.L("mcp").Warn("mcp write tool blocked by user setting",
				"req_id", applog.RequestID(ctx),
				"user_id", userID,
				"tool", toolName,
			)
			return okResponse(id, toolError("MCP 写入权限未开启：请在讯堰「设置 -> AI 与 MCP」中开启「允许 MCP 受控写入操作」后再试。"))
		}
	}

	var (
		res ToolCallResult
		err error
	)
	switch toolName {
	case "search_entries":
		res, err = s.toolSearchEntries(ctx, userID, params.Arguments)
	case "get_entry":
		res, err = s.toolGetEntry(ctx, userID, params.Arguments)
	case "list_feeds":
		res, err = s.toolListFeeds(ctx, userID, params.Arguments)
	case "list_annotations":
		res, err = s.toolListAnnotations(ctx, userID, params.Arguments)
	case "get_entry_links":
		res, err = s.toolGetEntryLinks(ctx, userID, params.Arguments)
	case "list_tags":
		res, err = s.toolListTags(ctx, userID)
	case "get_reading_stats":
		res, err = s.toolGetReadingStats(ctx, userID)
	case "semantic_search":
		res, err = s.toolSemanticSearch(ctx, userID, params.Arguments)
	case "save_read_later":
		res, err = s.toolSaveReadLater(ctx, userID, params.Arguments)
	case "link_entries":
		res, err = s.toolLinkEntries(ctx, userID, params.Arguments)
	case "add_entry_tag":
		res, err = s.toolAddEntryTag(ctx, userID, params.Arguments)
	default:
		return errorResponse(id, CodeInvalidParams, fmt.Sprintf("unknown tool: %s", toolName))
	}

	durMs := time.Since(start).Milliseconds()
	if err != nil {
		applog.L("mcp").Error("mcp tool execution error",
			"req_id", applog.RequestID(ctx),
			"user_id", userID,
			"tool", toolName,
			"duration_ms", durMs,
			"error", applog.RedactError(err),
		)
		return okResponse(id, toolError("工具执行失败，请稍后重试"))
	}

	applog.L("mcp").Info("mcp tool called",
		"req_id", applog.RequestID(ctx),
		"user_id", userID,
		"tool", toolName,
		"is_error", res.IsError,
		"duration_ms", durMs,
	)
	return okResponse(id, res)
}

func decodeToolArgs(raw json.RawMessage, dst any) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func (s *Server) toolSearchEntries(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		Query      string `json:"query"`
		Scope      string `json:"scope"`
		TargetID   int64  `json:"target_id"`
		OnlyUnread bool   `json:"only_unread"`
		Limit      int    `json:"limit"`
		Offset     int    `json:"offset"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil {
		return toolError("invalid arguments for search_entries"), nil
	}
	scope := strings.TrimSpace(args.Scope)
	if scope == "" {
		scope = "all"
	}
	switch scope {
	case "all", "pinned", "archived", "read_later", "feed", "folder", "tag":
	default:
		return toolError(fmt.Sprintf("unsupported scope: %s", scope)), nil
	}
	if (scope == "feed" || scope == "folder" || scope == "tag") && args.TargetID <= 0 {
		return toolError(fmt.Sprintf("target_id is required for scope=%s", scope)), nil
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	offset := args.Offset
	if offset < 0 {
		offset = 0
	}

	entries, total, err := s.store.ListEntries(ctx, db.EntryFilter{
		UserID:      userID,
		Scope:       scope,
		TargetID:    args.TargetID,
		OnlyUnread:  args.OnlyUnread,
		OmitContent: true,
		Query:       strings.TrimSpace(args.Query),
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		return ToolCallResult{}, err
	}

	type compactEntry struct {
		ID          int64     `json:"id"`
		FeedID      int64     `json:"feed_id"`
		FeedTitle   string    `json:"feed_title"`
		Title       string    `json:"title"`
		URL         string    `json:"url"`
		Author      string    `json:"author,omitempty"`
		Summary     string    `json:"summary,omitempty"`
		PublishedAt time.Time `json:"published_at"`
		IsRead      bool      `json:"is_read"`
		IsReadLater bool      `json:"is_read_later"`
		IsArchived  bool      `json:"is_archived,omitempty"`
		HasFulltext bool      `json:"has_fulltext"`
		Tags        []string  `json:"tags,omitempty"`
	}
	items := make([]compactEntry, 0, len(entries))
	for _, e := range entries {
		tagNames := make([]string, 0, len(e.Tags))
		for _, tg := range e.Tags {
			tagNames = append(tagNames, tg.Name)
		}
		items = append(items, compactEntry{
			ID:          e.ID,
			FeedID:      e.FeedID,
			FeedTitle:   e.FeedTitle,
			Title:       e.Title,
			URL:         e.URL,
			Author:      e.Author,
			Summary:     truncateRunes(strings.TrimSpace(e.Summary), 280),
			PublishedAt: e.PublishedAt,
			IsRead:      e.IsRead,
			IsReadLater: e.IsReadLater,
			IsArchived:  e.IsArchived,
			HasFulltext: e.HasFulltext,
			Tags:        tagNames,
		})
	}
	return toolJSON(map[string]any{
		"total":   total,
		"offset":  offset,
		"limit":   limit,
		"entries": items,
	}), nil
}

func (s *Server) toolGetEntry(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		EntryID            int64  `json:"entry_id"`
		Format             string `json:"format"`
		MaxChars           int    `json:"max_chars"`
		IncludeAnnotations *bool  `json:"include_annotations"`
		IncludeLinks       *bool  `json:"include_links"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || args.EntryID <= 0 {
		return toolError("entry_id must be a positive integer"), nil
	}
	includeAnnotations := true
	if args.IncludeAnnotations != nil {
		includeAnnotations = *args.IncludeAnnotations
	}
	includeLinks := true
	if args.IncludeLinks != nil {
		includeLinks = *args.IncludeLinks
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "text" {
		return toolError("format must be 'markdown' or 'text'"), nil
	}
	maxChars := args.MaxChars
	if maxChars <= 0 {
		maxChars = defaultEntryMaxChars
	}
	if maxChars < minEntryMaxChars {
		maxChars = minEntryMaxChars
	}
	if maxChars > maxEntryMaxChars {
		maxChars = maxEntryMaxChars
	}

	entry, err := s.store.GetEntryForUser(ctx, userID, args.EntryID)
	if err != nil {
		return ToolCallResult{}, err
	}
	if entry == nil {
		return toolError("entry not found"), nil
	}

	htmlBody := entry.ContentHTML
	sourceKind := "feed"
	if entry.HasFulltext && strings.TrimSpace(entry.FulltextHTML) != "" {
		htmlBody = entry.FulltextHTML
		sourceKind = "fulltext"
	}

	var body string
	if format == "text" {
		body = strings.TrimSpace(readability.ExtractPlainText(htmlBody))
	} else {
		md, convErr := htmltomarkdown.ConvertString(htmlBody)
		if convErr == nil && strings.TrimSpace(md) != "" {
			body = strings.TrimSpace(md)
		} else {
			body = strings.TrimSpace(readability.ExtractPlainText(htmlBody))
		}
	}
	if body == "" {
		body = strings.TrimSpace(entry.Summary)
	}

	truncated := false
	runes := []rune(body)
	if len(runes) > maxChars {
		body = string(runes[:maxChars]) + "\n\n...[truncated]"
		truncated = true
	}

	tagNames := make([]string, 0, len(entry.Tags))
	for _, tg := range entry.Tags {
		tagNames = append(tagNames, tg.Name)
	}

	payload := map[string]any{
		"id":            entry.ID,
		"feed_id":       entry.FeedID,
		"feed_title":    entry.FeedTitle,
		"title":         entry.Title,
		"url":           entry.URL,
		"author":        entry.Author,
		"published_at":  entry.PublishedAt,
		"is_read":       entry.IsRead,
		"is_read_later": entry.IsReadLater,
		"is_archived":   entry.IsArchived,
		"tags":          tagNames,
		"content_from":  sourceKind,
		"format":        format,
		"truncated":     truncated,
		"content":       body,
	}

	if includeAnnotations {
		anns, err := s.store.ListEntryAnnotations(ctx, userID, entry.ID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return toolError("entry not found"), nil
			}
			return ToolCallResult{}, err
		}
		if anns == nil {
			anns = []db.EntryAnnotation{}
		}
		payload["annotations"] = anns
	}
	if includeLinks {
		links, err := s.store.ListEntryLinks(ctx, userID, entry.ID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return toolError("entry not found"), nil
			}
			return ToolCallResult{}, err
		}
		outgoing := links.Outgoing
		if outgoing == nil {
			outgoing = []db.EntryLink{}
		}
		incoming := links.Incoming
		if incoming == nil {
			incoming = []db.EntryLink{}
		}
		payload["links"] = map[string]any{
			"outgoing": outgoing,
			"incoming": incoming,
		}
	}

	return toolJSON(payload), nil
}

func (s *Server) toolListFeeds(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		IncludeArchived bool  `json:"include_archived"`
		FolderID        int64 `json:"folder_id"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil {
		return toolError("invalid arguments for list_feeds"), nil
	}

	var conds []string
	var qArgs []any
	conds = append(conds, "f.user_id = ?", "f.unsubscribed_at IS NULL", db.ExcludeVirtualFeedAliasSQL)
	qArgs = append(qArgs, userID)
	if !args.IncludeArchived {
		conds = append(conds, "f.archived_at IS NULL")
	}
	if args.FolderID > 0 {
		conds = append(conds, "f.folder_id = ?")
		qArgs = append(qArgs, args.FolderID)
	}

	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT f.id, f.folder_id, COALESCE(fl.name, ''), f.title, f.feed_url, f.site_url,
		       f.is_pinned, f.archived_at IS NOT NULL,
		       COALESCE((SELECT COUNT(*) FROM entries e WHERE e.feed_id = f.id AND e.user_id = f.user_id AND e.is_read = 0 AND e.archived_at IS NULL), 0) AS unread_count
		FROM feeds f
		LEFT JOIN folders fl ON fl.id = f.folder_id AND fl.user_id = f.user_id
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY f.is_pinned DESC, f.title COLLATE NOCASE ASC
	`, qArgs...)
	if err != nil {
		return ToolCallResult{}, err
	}
	defer rows.Close()

	type feedItem struct {
		ID          int64  `json:"id"`
		FolderID    *int64 `json:"folder_id,omitempty"`
		FolderName  string `json:"folder_name,omitempty"`
		Title       string `json:"title"`
		FeedURL     string `json:"feed_url"`
		SiteURL     string `json:"site_url,omitempty"`
		IsPinned    bool   `json:"is_pinned"`
		IsArchived  bool   `json:"is_archived"`
		UnreadCount int    `json:"unread_count"`
	}
	feeds := []feedItem{}
	for rows.Next() {
		var item feedItem
		var fid sql.NullInt64
		var pinned, archived int
		if err := rows.Scan(&item.ID, &fid, &item.FolderName, &item.Title, &item.FeedURL, &item.SiteURL, &pinned, &archived, &item.UnreadCount); err != nil {
			return ToolCallResult{}, err
		}
		if fid.Valid {
			v := fid.Int64
			item.FolderID = &v
		}
		item.IsPinned = pinned != 0
		item.IsArchived = archived != 0
		feeds = append(feeds, item)
	}
	if err := rows.Err(); err != nil {
		return ToolCallResult{}, err
	}
	return toolJSON(map[string]any{
		"total": len(feeds),
		"feeds": feeds,
	}), nil
}

func (s *Server) toolListAnnotations(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		EntryID int64  `json:"entry_id"`
		Query   string `json:"query"`
		Limit   int    `json:"limit"`
		Offset  int    `json:"offset"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil {
		return toolError("invalid arguments for list_annotations"), nil
	}
	if args.EntryID > 0 {
		items, err := s.store.ListEntryAnnotations(ctx, userID, args.EntryID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return toolError("entry not found"), nil
			}
			return ToolCallResult{}, err
		}
		return toolJSON(map[string]any{
			"entry_id":    args.EntryID,
			"total":       len(items),
			"annotations": items,
		}), nil
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	offset := args.Offset
	if offset < 0 {
		offset = 0
	}
	items, total, err := s.store.ListUserAnnotations(ctx, userID, strings.TrimSpace(args.Query), limit, offset)
	if err != nil {
		return ToolCallResult{}, err
	}
	return toolJSON(map[string]any{
		"total":       total,
		"limit":       limit,
		"offset":      offset,
		"annotations": items,
	}), nil
}

func (s *Server) toolGetEntryLinks(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		EntryID int64 `json:"entry_id"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || args.EntryID <= 0 {
		return toolError("entry_id must be a positive integer"), nil
	}
	res, err := s.store.ListEntryLinks(ctx, userID, args.EntryID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return toolError("entry not found"), nil
		}
		return ToolCallResult{}, err
	}
	return toolJSON(map[string]any{
		"entry_id": args.EntryID,
		"outgoing": res.Outgoing,
		"incoming": res.Incoming,
	}), nil
}

func (s *Server) toolListTags(ctx context.Context, userID int64) (ToolCallResult, error) {
	rows, err := s.store.DB.QueryContext(ctx, `
		SELECT t.id, t.name, t.color, COUNT(et.entry_id) AS cnt
		FROM tags t
		LEFT JOIN entry_tags et ON et.tag_id = t.id
		WHERE t.user_id = ?
		GROUP BY t.id
		ORDER BY t.name COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return ToolCallResult{}, err
	}
	defer rows.Close()

	type tagItem struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
		Count int    `json:"count"`
	}
	tags := []tagItem{}
	for rows.Next() {
		var t tagItem
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.Count); err != nil {
			return ToolCallResult{}, err
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return ToolCallResult{}, err
	}
	return toolJSON(map[string]any{
		"total": len(tags),
		"tags":  tags,
	}), nil
}

func (s *Server) toolGetReadingStats(ctx context.Context, userID int64) (ToolCallResult, error) {
	stats, err := s.store.GetUserStorageStats(ctx, userID)
	if err != nil {
		return ToolCallResult{}, err
	}
	annCount, err := s.store.CountUserAnnotations(ctx, userID)
	if err != nil {
		return ToolCallResult{}, err
	}
	return toolJSON(map[string]any{
		"feed_count":           stats.FeedCount,
		"entry_count":          stats.EntryCount,
		"unread_count":         stats.UnreadCount,
		"read_later_count":     stats.ReadLaterCount,
		"protected_count":      stats.ProtectedCount,
		"media_archived_count": stats.MediaArchivedCount,
		"annotations_count":    annCount,
	}), nil
}

func (s *Server) toolSemanticSearch(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	if s.vector == nil || !s.vector.IsReady(ctx) {
		return toolError("向量语义搜索未启用：请由管理员在「设置 -> AI 与 MCP」中配置 Embedding 服务并开启向量功能。"), nil
	}
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || strings.TrimSpace(args.Query) == "" {
		return toolError("query is required for semantic_search"), nil
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 30 {
		limit = 30
	}
	results, model, err := s.vector.SearchEntries(ctx, userID, args.Query, limit)
	if err != nil {
		if errors.Is(err, vector.ErrNotConfigured) {
			return toolError(err.Error()), nil
		}
		return ToolCallResult{}, err
	}
	type compactMatch struct {
		ID          int64     `json:"id"`
		FeedTitle   string    `json:"feed_title"`
		Title       string    `json:"title"`
		URL         string    `json:"url"`
		Summary     string    `json:"summary,omitempty"`
		PublishedAt time.Time `json:"published_at"`
		Score       float64   `json:"score"`
	}
	items := make([]compactMatch, 0, len(results))
	for _, r := range results {
		items = append(items, compactMatch{
			ID:          r.ID,
			FeedTitle:   r.FeedTitle,
			Title:       r.Title,
			URL:         r.URL,
			Summary:     truncateRunes(strings.TrimSpace(r.Summary), 240),
			PublishedAt: r.PublishedAt,
			Score:       r.Score,
		})
	}
	return toolJSON(map[string]any{
		"model":   model,
		"total":   len(items),
		"entries": items,
	}), nil
}

func (s *Server) toolSaveReadLater(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		EntryID   int64 `json:"entry_id"`
		ReadLater *bool `json:"read_later"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || args.EntryID <= 0 {
		return toolError("entry_id must be a positive integer"), nil
	}
	want := true
	if args.ReadLater != nil {
		want = *args.ReadLater
	}

	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return ToolCallResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	val := 0
	if want {
		val = 1
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE entries SET is_read_later = ?, read_later_updated_at = ?
		WHERE id = ? AND user_id = ?
	`, val, time.Now().UTC(), args.EntryID, userID)
	if err != nil {
		return ToolCallResult{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return toolError("entry not found"), nil
	}
	if _, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{args.EntryID}); err != nil {
		return ToolCallResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ToolCallResult{}, err
	}
	if want && s.onEntryProtected != nil {
		s.onEntryProtected(args.EntryID)
	}
	return toolJSON(map[string]any{
		"ok":            true,
		"entry_id":      args.EntryID,
		"is_read_later": want,
	}), nil
}

func (s *Server) toolLinkEntries(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		SourceEntryID int64  `json:"source_entry_id"`
		TargetEntryID int64  `json:"target_entry_id"`
		Note          string `json:"note"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || args.SourceEntryID <= 0 || args.TargetEntryID <= 0 {
		return toolError("source_entry_id and target_entry_id must be positive integers"), nil
	}
	link, err := s.store.CreateManualEntryLink(ctx, userID, args.SourceEntryID, args.TargetEntryID, args.Note)
	if err != nil {
		if errors.Is(err, db.ErrInvalidEntryLink) {
			return toolError(err.Error()), nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			return toolError("source or target entry not found"), nil
		}
		return ToolCallResult{}, err
	}
	return toolJSON(link), nil
}

func (s *Server) toolAddEntryTag(ctx context.Context, userID int64, rawArgs json.RawMessage) (ToolCallResult, error) {
	var args struct {
		EntryID int64  `json:"entry_id"`
		TagName string `json:"tag_name"`
		Color   string `json:"color"`
	}
	if err := decodeToolArgs(rawArgs, &args); err != nil || args.EntryID <= 0 {
		return toolError("entry_id must be a positive integer"), nil
	}
	name := strings.TrimSpace(args.TagName)
	if name == "" || len([]rune(name)) > 64 {
		return toolError("tag_name must be 1 to 64 characters"), nil
	}
	color := strings.TrimSpace(args.Color)
	if !hexColorRe.MatchString(color) {
		color = "#0ea5e9"
	}

	tx, err := s.store.DB.BeginTx(ctx, nil)
	if err != nil {
		return ToolCallResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var owned int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM entries WHERE id = ? AND user_id = ?`, args.EntryID, userID).Scan(&owned); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return toolError("entry not found"), nil
		}
		return ToolCallResult{}, err
	}

	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tags(user_id, name, color) VALUES (?, ?, ?)`, userID, name, color); err != nil {
		return ToolCallResult{}, err
	}
	var tagID int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE user_id = ? AND name = ?`, userID, name).Scan(&tagID); err != nil {
		return ToolCallResult{}, err
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO entry_tags(entry_id, tag_id) VALUES (?, ?)`, args.EntryID, tagID)
	if err != nil {
		return ToolCallResult{}, err
	}
	attached := false
	if n, _ := res.RowsAffected(); n > 0 {
		attached = true
		if _, err := db.TouchEntriesSyncSeqTx(ctx, tx, []int64{args.EntryID}); err != nil {
			return ToolCallResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ToolCallResult{}, err
	}
	if attached && s.onEntryProtected != nil {
		s.onEntryProtected(args.EntryID)
	}
	return toolJSON(map[string]any{
		"ok":             true,
		"entry_id":       args.EntryID,
		"tag_id":         tagID,
		"tag_name":       name,
		"newly_attached": attached,
	}), nil
}

func okResponse(id json.RawMessage, result any) *RPCResponse {
	return &RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func errorResponse(id json.RawMessage, code int, msg string) *RPCResponse {
	respID := id
	if len(strings.TrimSpace(string(respID))) == 0 {
		respID = json.RawMessage("null")
	}
	return &RPCResponse{
		JSONRPC: "2.0",
		ID:      respID,
		Error: &RPCError{
			Code:    code,
			Message: msg,
		},
	}
}

func toolJSON(v any) ToolCallResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return toolError("failed to serialize tool response")
	}
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: string(b)}},
	}
}

func toolError(msg string) ToolCallResult {
	return ToolCallResult{
		Content: []ToolContent{{Type: "text", Text: msg}},
		IsError: true,
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
