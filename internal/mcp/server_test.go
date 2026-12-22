package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/feedweir/feedweir/internal/db"
)

func TestMCPServerToolsPermissionsAndIsolation(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	insertUser := func(name string) int64 {
		res, e := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES (?, 'hash', 'user')`, name)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := res.LastInsertId()
		return id
	}
	alice := insertUser("alice")
	bob := insertUser("bob")

	resF1, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, is_pinned) VALUES (?, 'TechBlog', 'https://tech.example.com/rss', 1)`, alice)
	f1, _ := resF1.LastInsertId()
	resF2, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url, archived_at) VALUES (?, 'OldBlog', 'https://old.example.com/rss', CURRENT_TIMESTAMP)`, alice)
	f2, _ := resF2.LastInsertId()
	resFB, _ := store.DB.ExecContext(ctx, `INSERT INTO feeds(user_id, title, feed_url) VALUES (?, 'BobBlog', 'https://bob.example.com/rss')`, bob)
	fBob, _ := resFB.LastInsertId()

	now := time.Now().UTC()
	insEntry := func(uid, fid int64, guid, title, html string) int64 {
		r, e := store.DB.ExecContext(ctx, `
			INSERT INTO entries(user_id, feed_id, feed_title_snapshot, guid, title, url, summary, content_html, published_at)
			VALUES (?, ?, 'Feed', ?, ?, ?, '摘要文本', ?, ?)
		`, uid, fid, guid, title, "https://example.com/"+guid, html, now)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := r.LastInsertId()
		_ = store.SyncEntryFTS(ctx, id, title, "摘要文本", title+" "+html, "")
		return id
	}

	e1 := insEntry(alice, f1, "e1", "深入理解 SQLite 架构", "<h2>架构概览</h2><p>SQLite 是嵌入式关系型数据库的典范。</p>")
	e2 := insEntry(alice, f1, "e2", "Go 并发编程模式", "<p>Goroutine 与 Channel 最佳实践。</p>")
	_ = insEntry(alice, f2, "e-arch", "已归档旧文", "<p>archive</p>")
	eBob := insEntry(bob, fBob, "b1", "Bob 私有 SQLite 笔记", "<p>secret</p>")

	if _, err := store.CreateEntryAnnotation(ctx, alice, e1, db.EntryAnnotation{
		ViewMode:  "feed",
		QuoteText: "嵌入式关系型数据库",
		Note:      fmt.Sprintf("对比 [[entry:%d|Go 并发编程模式]]", e2),
	}); err != nil {
		t.Fatalf("seed annotation: %v", err)
	}

	srv := NewServer(store)

	// 1. Initialize & notifications/initialized
	initResp := srv.HandleRequest(ctx, alice, RPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  "initialize",
		Params:  json.RawMessage(`{"protocolVersion":"2025-03-26"}`),
	})
	if initResp == nil || initResp.Error != nil {
		t.Fatalf("initialize failed: %+v", initResp)
	}
	if notif := srv.HandleRequest(ctx, alice, RPCRequest{JSONRPC: "2.0", Method: "notifications/initialized"}); notif != nil {
		t.Fatalf("expected nil for notification, got %+v", notif)
	}

	// 2. Default tools/list must expose only the 7 read-only tools.
	listResp := srv.HandleRequest(ctx, alice, RPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`2`),
		Method:  "tools/list",
	})
	if listResp == nil || listResp.Error != nil {
		t.Fatalf("tools/list failed: %+v", listResp)
	}
	listMap := listResp.Result.(map[string]any)
	tools := listMap["tools"].([]ToolDefinition)
	if len(tools) != 7 {
		t.Fatalf("expected 7 read-only tools by default, got %d", len(tools))
	}

	callTool := func(uid int64, name string, args any) ToolCallResult {
		argBytes, _ := json.Marshal(args)
		paramsBytes, _ := json.Marshal(map[string]any{"name": name, "arguments": json.RawMessage(argBytes)})
		resp := srv.HandleRequest(ctx, uid, RPCRequest{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`"call"`),
			Method:  "tools/call",
			Params:  paramsBytes,
		})
		if resp == nil || resp.Error != nil {
			t.Fatalf("tools/call %s rpc error: %+v", name, resp)
		}
		return resp.Result.(ToolCallResult)
	}

	// 3. Read tools work and enforce user isolation.
	searchRes := callTool(alice, "search_entries", map[string]any{"query": "SQLite"})
	if searchRes.IsError || !strings.Contains(searchRes.Content[0].Text, "深入理解 SQLite 架构") || strings.Contains(searchRes.Content[0].Text, "Bob") {
		t.Fatalf("unexpected search_entries for alice: %+v", searchRes)
	}
	entryRes := callTool(alice, "get_entry", map[string]any{"entry_id": e1, "format": "markdown"})
	if entryRes.IsError || !strings.Contains(entryRes.Content[0].Text, "架构概览") {
		t.Fatalf("unexpected get_entry markdown: %+v", entryRes)
	}
	var entryPayload map[string]any
	if err := json.Unmarshal([]byte(entryRes.Content[0].Text), &entryPayload); err != nil {
		t.Fatalf("unmarshal get_entry payload: %v", err)
	}
	if _, ok := entryPayload["annotations"]; !ok || !strings.Contains(entryRes.Content[0].Text, "嵌入式关系型数据库") {
		t.Fatalf("expected get_entry to include annotations by default: %+v", entryRes)
	}
	if _, ok := entryPayload["links"]; !ok || !strings.Contains(entryRes.Content[0].Text, "Go 并发编程模式") {
		t.Fatalf("expected get_entry to include links by default: %+v", entryRes)
	}
	entryBodyOnlyRes := callTool(alice, "get_entry", map[string]any{
		"entry_id":            e1,
		"format":              "markdown",
		"include_annotations": false,
		"include_links":       false,
	})
	if entryBodyOnlyRes.IsError {
		t.Fatalf("unexpected get_entry without annotations/links: %+v", entryBodyOnlyRes)
	}
	var entryBodyOnlyPayload map[string]any
	if err := json.Unmarshal([]byte(entryBodyOnlyRes.Content[0].Text), &entryBodyOnlyPayload); err != nil {
		t.Fatalf("unmarshal get_entry body-only payload: %v", err)
	}
	if _, ok := entryBodyOnlyPayload["annotations"]; ok {
		t.Fatalf("expected annotations omitted when include_annotations=false: %s", entryBodyOnlyRes.Content[0].Text)
	}
	if _, ok := entryBodyOnlyPayload["links"]; ok {
		t.Fatalf("expected links omitted when include_links=false: %s", entryBodyOnlyRes.Content[0].Text)
	}
	// Empty annotations/outgoing must serialize as empty JSON arrays, never null.
	e2Res := callTool(alice, "get_entry", map[string]any{"entry_id": e2})
	if e2Res.IsError {
		t.Fatalf("unexpected get_entry for e2: %+v", e2Res)
	}
	var e2Payload struct {
		Annotations []json.RawMessage `json:"annotations"`
		Links       struct {
			Outgoing []json.RawMessage `json:"outgoing"`
			Incoming []json.RawMessage `json:"incoming"`
		} `json:"links"`
	}
	if err := json.Unmarshal([]byte(e2Res.Content[0].Text), &e2Payload); err != nil {
		t.Fatalf("unmarshal e2 get_entry payload: %v", err)
	}
	if e2Payload.Annotations == nil || len(e2Payload.Annotations) != 0 {
		t.Fatalf("expected non-nil empty annotations slice on e2, got %#v", e2Payload.Annotations)
	}
	if e2Payload.Links.Outgoing == nil || len(e2Payload.Links.Outgoing) != 0 {
		t.Fatalf("expected non-nil empty outgoing links slice on e2, got %#v", e2Payload.Links.Outgoing)
	}
	if len(e2Payload.Links.Incoming) != 1 {
		t.Fatalf("expected 1 incoming backlink on e2, got %d", len(e2Payload.Links.Incoming))
	}
	bobGetAlice := callTool(bob, "get_entry", map[string]any{"entry_id": e1})
	if !bobGetAlice.IsError {
		t.Fatalf("bob must not read alice's entry: %+v", bobGetAlice)
	}
	feedsRes := callTool(alice, "list_feeds", map[string]any{"include_archived": false})
	if feedsRes.IsError || !strings.Contains(feedsRes.Content[0].Text, "TechBlog") || strings.Contains(feedsRes.Content[0].Text, "OldBlog") {
		t.Fatalf("unexpected list_feeds active only: %+v", feedsRes)
	}
	annRes := callTool(alice, "list_annotations", map[string]any{"entry_id": e1})
	if annRes.IsError || !strings.Contains(annRes.Content[0].Text, "嵌入式关系型数据库") {
		t.Fatalf("unexpected list_annotations: %+v", annRes)
	}
	linksRes := callTool(alice, "get_entry_links", map[string]any{"entry_id": e2})
	if linksRes.IsError || !strings.Contains(linksRes.Content[0].Text, "深入理解 SQLite 架构") {
		t.Fatalf("expected incoming mention backlink on e2: %+v", linksRes)
	}
	statsRes := callTool(alice, "get_reading_stats", map[string]any{})
	if statsRes.IsError || !strings.Contains(statsRes.Content[0].Text, `"annotations_count": 1`) {
		t.Fatalf("unexpected get_reading_stats: %+v", statsRes)
	}

	// 4. Write tools blocked by default.
	blocked := callTool(alice, "save_read_later", map[string]any{"entry_id": e1, "read_later": true})
	if !blocked.IsError {
		t.Fatalf("expected save_read_later blocked when mcp_write_enabled=false")
	}

	// 5. Enable mcp_write_enabled for alice -> tools/list exposes 10 tools & write tools work.
	if err := store.UpdateSettingsForUser(ctx, alice, false, map[string]string{"mcp_write_enabled": "true"}); err != nil {
		t.Fatalf("enable mcp_write_enabled: %v", err)
	}
	listResp2 := srv.HandleRequest(ctx, alice, RPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`3`),
		Method:  "tools/list",
	})
	if len(listResp2.Result.(map[string]any)["tools"].([]ToolDefinition)) != 10 {
		t.Fatalf("expected 10 tools when mcp_write_enabled=true")
	}

	rlRes := callTool(alice, "save_read_later", map[string]any{"entry_id": e1, "read_later": true})
	if rlRes.IsError {
		t.Fatalf("save_read_later failed: %+v", rlRes)
	}
	updatedE1, _ := store.GetEntryForUser(ctx, alice, e1)
	if updatedE1 == nil || !updatedE1.IsReadLater {
		t.Fatalf("expected e1 is_read_later=true, got %+v", updatedE1)
	}

	tagRes := callTool(alice, "add_entry_tag", map[string]any{"entry_id": e1, "tag_name": "数据库", "color": "bad;css"})
	if tagRes.IsError {
		t.Fatalf("add_entry_tag failed: %+v", tagRes)
	}
	tagsList := callTool(alice, "list_tags", map[string]any{})
	if tagsList.IsError || !strings.Contains(tagsList.Content[0].Text, "数据库") || !strings.Contains(tagsList.Content[0].Text, "#0ea5e9") {
		t.Fatalf("expected sanitized tag in list_tags: %+v", tagsList)
	}

	linkWriteRes := callTool(alice, "link_entries", map[string]any{"source_entry_id": e2, "target_entry_id": e1, "note": "延伸阅读"})
	if linkWriteRes.IsError {
		t.Fatalf("link_entries failed: %+v", linkWriteRes)
	}
	crossLinkRes := callTool(alice, "link_entries", map[string]any{"source_entry_id": e1, "target_entry_id": eBob})
	if !crossLinkRes.IsError {
		t.Fatalf("alice must not link to bob's entry: %+v", crossLinkRes)
	}
}
