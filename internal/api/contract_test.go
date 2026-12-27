package api

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/feedweir/feedweir/internal/auth"
	"github.com/feedweir/feedweir/internal/config"
	"github.com/feedweir/feedweir/internal/db"
)

type openAPISpec struct {
	routes   map[string]bool
	schemas  map[string]map[string]bool
	required map[string][]string
}

// parseMinimalOpenAPI extracts paths, component schema property sets, and inline `required: [...]` lists
// using indentation-based parsing to keep contract tests zero-dependency. It does not handle arbitrary YAML
// features such as multi-line block-sequence `required:` lists or $ref inheritance (`allOf`).
func parseMinimalOpenAPI(t *testing.T, path string) openAPISpec {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read openapi spec %s: %v", path, err)
	}
	spec := openAPISpec{
		routes:   make(map[string]bool),
		schemas:  make(map[string]map[string]bool),
		required: make(map[string][]string),
	}

	section := ""
	curPath := ""
	curSchema := ""
	inSchemas := false
	inSchemaProps := false

	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inSchemas = false
			inSchemaProps = false
			curPath = ""
			curSchema = ""
			if strings.HasPrefix(trimmed, "paths:") {
				section = "paths"
			} else if strings.HasPrefix(trimmed, "components:") {
				section = "components"
			} else {
				section = trimmed
			}
			continue
		}

		switch section {
		case "paths":
			if indent == 2 && strings.HasPrefix(trimmed, "/api/") && strings.HasSuffix(trimmed, ":") {
				curPath = strings.TrimSuffix(trimmed, ":")
			} else if indent == 4 && curPath != "" && strings.HasSuffix(trimmed, ":") {
				method := strings.ToUpper(strings.TrimSuffix(trimmed, ":"))
				switch method {
				case "GET", "POST", "PUT", "PATCH", "DELETE":
					spec.routes[method+" "+curPath] = true
				}
			}
		case "components":
			if indent == 2 {
				inSchemas = trimmed == "schemas:"
				inSchemaProps = false
				curSchema = ""
				continue
			}
			if !inSchemas {
				continue
			}
			if indent == 4 && strings.HasSuffix(trimmed, ":") {
				curSchema = strings.TrimSuffix(trimmed, ":")
				spec.schemas[curSchema] = make(map[string]bool)
				inSchemaProps = false
			} else if indent == 6 && curSchema != "" {
				inSchemaProps = trimmed == "properties:"
				if strings.HasPrefix(trimmed, "required: [") && strings.HasSuffix(trimmed, "]") {
					inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, "required: ["), "]")
					for _, part := range strings.Split(inner, ",") {
						key := strings.TrimSpace(part)
						if key != "" {
							spec.required[curSchema] = append(spec.required[curSchema], key)
						}
					}
				}
			} else if indent == 8 && curSchema != "" && inSchemaProps {
				if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
					prop := strings.TrimSpace(trimmed[:idx])
					spec.schemas[curSchema][prop] = true
				}
			}
		}
	}
	return spec
}

func extractRouterRoutes(t *testing.T, routerPath string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, routerPath, nil, 0)
	if err != nil {
		t.Fatalf("parse router.go: %v", err)
	}
	routes := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleFunc" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val := strings.Trim(lit.Value, `"`)
		parts := strings.Fields(val)
		if len(parts) == 2 && strings.HasPrefix(parts[1], "/api/") {
			routes[parts[0]+" "+parts[1]] = true
		}
		return true
	})
	return routes
}

func TestOpenAPIRouteCoverage(t *testing.T) {
	specPath := filepath.Join("..", "..", "docs", "api", "openapi.yaml")
	spec := parseMinimalOpenAPI(t, specPath)
	routerRoutes := extractRouterRoutes(t, "router.go")

	var missingInSpec []string
	for r := range routerRoutes {
		if !spec.routes[r] {
			missingInSpec = append(missingInSpec, r)
		}
	}
	var extraInSpec []string
	for r := range spec.routes {
		if !routerRoutes[r] {
			extraInSpec = append(extraInSpec, r)
		}
	}
	sort.Strings(missingInSpec)
	sort.Strings(extraInSpec)
	if len(missingInSpec) > 0 || len(extraInSpec) > 0 {
		t.Fatalf("OpenAPI route drift:\n  missing in openapi.yaml: %v\n  extra in openapi.yaml: %v", missingInSpec, extraInSpec)
	}
}

func assertKeysInSchema(t *testing.T, spec openAPISpec, schemaName string, obj map[string]any) {
	t.Helper()
	props, ok := spec.schemas[schemaName]
	if !ok {
		t.Fatalf("schema %s missing in openapi.yaml", schemaName)
	}
	var unknown []string
	for k := range obj {
		if !props[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		t.Fatalf("live payload for %s has undocumented keys: %v", schemaName, unknown)
	}
	var missing []string
	for _, reqKey := range spec.required[schemaName] {
		if _, exists := obj[reqKey]; !exists {
			missing = append(missing, reqKey)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("live payload for %s missing required keys: %v", schemaName, missing)
	}
}

func TestOpenAPIKeyEndpointPayloads(t *testing.T) {
	specPath := filepath.Join("..", "..", "docs", "api", "openapi.yaml")
	spec := parseMinimalOpenAPI(t, specPath)

	tmpDir := t.TempDir()
	store, err := db.Open(tmpDir)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	authSvc := auth.NewService(store, false)
	cfg := &config.Config{DataDir: tmpDir}
	apiSrv := NewServer(cfg, store, authSvc, nil, nil, nil, context.Background())
	ts := httptest.NewServer(apiSrv.Handler())
	defer ts.Close()

	decodeMap := func(resp *http.Response) map[string]any {
		t.Helper()
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode JSON from %s: %v", resp.Request.URL.Path, err)
		}
		return out
	}

	// Public endpoints
	hResp, err := http.Get(ts.URL + "/api/health")
	if err != nil || hResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/health failed: %v", err)
	}
	assertKeysInSchema(t, spec, "HealthResponse", decodeMap(hResp))

	stResp, err := http.Get(ts.URL + "/api/auth/status")
	if err != nil || stResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/auth/status failed: %v", err)
	}
	assertKeysInSchema(t, spec, "AuthStatusResponse", decodeMap(stResp))

	// Bootstrap admin + login via Bearer token
	if _, err := authSvc.CreateUser(context.Background(), "admin", "password123", auth.RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	loginBody, _ := json.Marshal(map[string]string{
		"username":    "admin",
		"password":    "password123",
		"client_type": "desktop",
		"client_name": "contract-test",
	})
	lResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || lResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/auth/login failed: %v", err)
	}
	loginMap := decodeMap(lResp)
	assertKeysInSchema(t, spec, "LoginResponse", loginMap)
	tok, _ := loginMap["token"].(string)
	if tok == "" {
		t.Fatalf("expected bearer token from login")
	}

	getAuth := func(path string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s failed: err=%v resp=%v", path, err, resp)
		}
		return decodeMap(resp)
	}

	boot := getAuth("/api/sync/bootstrap")
	assertKeysInSchema(t, spec, "SyncBootstrapResponse", boot)
	if caps, ok := boot["capabilities"].(map[string]any); ok {
		assertKeysInSchema(t, spec, "SyncCapabilities", caps)
	} else {
		t.Fatalf("expected capabilities object in /api/sync/bootstrap")
	}

	changes := getAuth("/api/sync/changes?since_seq=0")
	assertKeysInSchema(t, spec, "SyncChangesResponse", changes)

	locate := getAuth("/api/locate?type=entry&u=https://example.com/missing")
	assertKeysInSchema(t, spec, "LocateResponse", locate)

	// Seed a feed and entry to verify Folder/Feed/Tag/Entry/ShareLink schemas.
	postAuth := func(path string, body any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil || (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated) {
			t.Fatalf("POST %s failed: err=%v status=%v", path, err, resp.StatusCode)
		}
		return decodeMap(resp)
	}

	folder := postAuth("/api/folders", map[string]any{"name": "Tech", "sort_order": 1})
	assertKeysInSchema(t, spec, "Folder", folder)

	tag := postAuth("/api/tags", map[string]any{"name": "Go", "color": "#0ea5e9"})
	assertKeysInSchema(t, spec, "Tag", tag)

	resFeed, err := store.DB.ExecContext(context.Background(), `INSERT INTO feeds(user_id, title, feed_url) VALUES (1, 'Blog', 'https://blog.example/rss.xml')`)
	if err != nil {
		t.Fatalf("insert feed: %v", err)
	}
	feedID, _ := resFeed.LastInsertId()
	resEntry, err := store.DB.ExecContext(context.Background(), `INSERT INTO entries(user_id, feed_id, guid, title, url, content_html) VALUES (1, ?, 'g1', 'Hello', 'https://blog.example/hello', '<p>hi</p>')`, feedID)
	if err != nil {
		t.Fatalf("insert entry: %v", err)
	}
	entryID, _ := resEntry.LastInsertId()

	feedsResp := getAuth("/api/feeds")
	if items, ok := feedsResp["feeds"].([]any); ok && len(items) > 0 {
		assertKeysInSchema(t, spec, "Feed", items[0].(map[string]any))
	} else {
		t.Fatalf("expected seeded feed in GET /api/feeds")
	}

	entriesResp := getAuth("/api/entries")
	if len(entriesResp) != 2 {
		t.Fatalf("expected GET /api/entries wrapper to contain only {entries, total}, got keys: %v", entriesResp)
	}
	if _, hasTotal := entriesResp["total"]; !hasTotal {
		t.Fatalf("expected total in GET /api/entries")
	}
	if items, ok := entriesResp["entries"].([]any); ok && len(items) > 0 {
		assertKeysInSchema(t, spec, "Entry", items[0].(map[string]any))
	} else {
		t.Fatalf("expected seeded entry in GET /api/entries")
	}

	share := postAuth("/api/share-links", map[string]any{"type": "entry", "entry_id": entryID})
	assertKeysInSchema(t, spec, "ShareLinkResponse", share)

	settingsResp := getAuth("/api/settings")
	if _, ok := settingsResp["settings"].(map[string]any); !ok || len(settingsResp) != 1 {
		t.Fatalf("expected GET /api/settings to return {settings: object}, got: %v", settingsResp)
	}
	foldersResp := getAuth("/api/folders")
	if items, ok := foldersResp["folders"].([]any); !ok || len(items) == 0 || len(foldersResp) != 1 {
		t.Fatalf("expected GET /api/folders to return {folders: [Folder...]}, got: %v", foldersResp)
	} else {
		assertKeysInSchema(t, spec, "Folder", items[0].(map[string]any))
	}
	tagsResp := getAuth("/api/tags")
	if items, ok := tagsResp["tags"].([]any); !ok || len(items) == 0 || len(tagsResp) != 1 {
		t.Fatalf("expected GET /api/tags to return {tags: [Tag...]}, got: %v", tagsResp)
	} else {
		assertKeysInSchema(t, spec, "Tag", items[0].(map[string]any))
	}
}

func parseTSInterfaceFields(t *testing.T, path string, names []string) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	out := make(map[string][]string)
	headerRe := regexp.MustCompile(`^export\s+interface\s+(\w+)\s*(?:extends\s+\w+\s*)?\{`)
	fieldRe := regexp.MustCompile(`^\s+(\w+)\??\s*:`)

	cur := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if m := headerRe.FindStringSubmatch(line); m != nil && want[m[1]] {
			cur = m[1]
			continue
		}
		if cur != "" {
			if strings.HasPrefix(strings.TrimSpace(line), "}") {
				cur = ""
				continue
			}
			if fm := fieldRe.FindStringSubmatch(line); fm != nil {
				out[cur] = append(out[cur], fm[1])
			}
		}
	}
	return out
}

func TestCrossClientDTOFieldParity(t *testing.T) {
	specPath := filepath.Join("..", "..", "docs", "api", "openapi.yaml")
	spec := parseMinimalOpenAPI(t, specPath)

	sharedDTOs := []string{
		"Folder",
		"Feed",
		"Tag",
		"Entry",
		"EntryAnnotation",
		"AnnotationComment",
	}

	clientFiles := map[string]string{
		"web":       filepath.Join("..", "..", "web", "src", "types.ts"),
		"harmonyos": filepath.Join("..", "..", "clients", "harmonyos", "entry", "src", "main", "ets", "model", "Types.ets"),
	}

	for client, path := range clientFiles {
		parsed := parseTSInterfaceFields(t, path, sharedDTOs)
		for _, dto := range sharedDTOs {
			fields := parsed[dto]
			if len(fields) == 0 {
				t.Fatalf("%s missing interface %s in %s", client, dto, path)
			}
			props := spec.schemas[dto]
			var missing []string
			for _, f := range fields {
				if !props[f] {
					missing = append(missing, f)
				}
			}
			if len(missing) > 0 {
				t.Fatalf("%s DTO %s has fields absent from openapi.yaml: %v", client, dto, missing)
			}
		}
	}

	// Verify HarmonyOS MarkReadResponse matches openapi.yaml (prevents undoable/marked_entry_ids drift).
	harmonyTypesPath := clientFiles["harmonyos"]
	hmParsed := parseTSInterfaceFields(t, harmonyTypesPath, []string{"MarkReadResponse"})
	hmFields := hmParsed["MarkReadResponse"]
	if len(hmFields) == 0 {
		t.Fatalf("harmonyos missing interface MarkReadResponse in %s", harmonyTypesPath)
	}
	mrProps := spec.schemas["MarkReadResponse"]
	var mrMissing []string
	for _, f := range hmFields {
		if !mrProps[f] {
			mrMissing = append(mrMissing, f)
		}
	}
	if len(mrMissing) > 0 {
		t.Fatalf("harmonyos DTO MarkReadResponse has fields absent from openapi.yaml: %v", mrMissing)
	}
}
