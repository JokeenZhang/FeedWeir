package siyuan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/httputil"
)

const requestTimeout = 20 * time.Second

// Notebook describes a SiYuan Note notebook returned by /api/notebook/lsNotebooks.
type Notebook struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Closed bool   `json:"closed"`
}

// Client talks to a SiYuan Note Kernel HTTP API using Token authentication.
type Client struct {
	baseURL    string
	apiToken   string
	httpClient *http.Client
}

type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// NormalizePathPrefix cleans a SiYuan document path prefix and rejects traversal segments.
func NormalizePathPrefix(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "/FeedWeir", nil
	}
	if strings.ContainsAny(trimmed, "\r\n\x00\\") {
		return "", errors.New("思源文档路径前缀包含非法字符")
	}
	parts := strings.Split(trimmed, "/")
	var clean []string
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", errors.New("思源文档路径前缀不能包含相对路径段")
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "/FeedWeir", nil
	}
	return "/" + strings.Join(clean, "/"), nil
}

// NewClient validates baseURL against SSRF rules and returns a configured SiYuan API client.
func NewClient(baseURL, apiToken string, allowPrivate bool) (*Client, error) {
	trimmedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedURL == "" {
		return nil, errors.New("请先填写思源笔记服务地址")
	}
	if strings.ContainsAny(apiToken, "\r\n") {
		return nil, errors.New("思源 API Token 格式非法")
	}
	if strings.TrimSpace(apiToken) == "" {
		return nil, errors.New("请先填写思源笔记 API Token")
	}
	if _, err := httputil.ValidateURL(trimmedURL, allowPrivate); err != nil {
		return nil, fmt.Errorf("思源服务地址无效或被安全策略拦截: %w", err)
	}
	httpClient, err := httputil.NewClient(httputil.ClientOptions{
		Timeout:        requestTimeout,
		AllowPrivateIP: allowPrivate,
	})
	if err != nil {
		return nil, err
	}
	// Do not follow redirects so Authorization: Token is never forwarded across hops or downgraded to HTTP.
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		baseURL:    trimmedURL,
		apiToken:   strings.TrimSpace(apiToken),
		httpClient: httpClient,
	}, nil
}

func (c *Client) postJSON(ctx context.Context, path string, payload any) (*apiEnvelope, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+path, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Token "+c.apiToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("思源笔记鉴权失败，请检查 API Token")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("思源笔记返回异常状态码 %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, errors.New("无法解析思源笔记返回 JSON")
	}
	return &env, nil
}

// ListNotebooks fetches notebooks from SiYuan kernel API.
func (c *Client) ListNotebooks(ctx context.Context) ([]Notebook, error) {
	env, err := c.postJSON(ctx, "/api/notebook/lsNotebooks", map[string]any{})
	if err != nil {
		return nil, err
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("思源返回错误: %s", env.Msg)
	}
	var data struct {
		Notebooks []Notebook `json:"notebooks"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, errors.New("解析笔记本列表失败")
	}
	if data.Notebooks == nil {
		return []Notebook{}, nil
	}
	return data.Notebooks, nil
}

// CreateDocWithMd creates a SiYuan document from Markdown and returns its block ID.
func (c *Client) CreateDocWithMd(ctx context.Context, notebookID, docPath, markdown string) (string, error) {
	env, err := c.postJSON(ctx, "/api/filetree/createDocWithMd", map[string]any{
		"notebook": notebookID,
		"path":     docPath,
		"markdown": markdown,
	})
	if err != nil {
		return "", err
	}
	if env.Code != 0 {
		return "", fmt.Errorf("创建思源文档失败: %s", env.Msg)
	}
	var docID string
	if err := json.Unmarshal(env.Data, &docID); err != nil || strings.TrimSpace(docID) == "" {
		return "", errors.New("思源未返回有效文档 ID")
	}
	return strings.TrimSpace(docID), nil
}

// SetBlockAttrs writes custom attributes onto a SiYuan block or document.
func (c *Client) SetBlockAttrs(ctx context.Context, blockID string, attrs map[string]string) error {
	env, err := c.postJSON(ctx, "/api/attr/setBlockAttrs", map[string]any{
		"id":    blockID,
		"attrs": attrs,
	})
	if err != nil {
		return err
	}
	if env.Code != 0 {
		return fmt.Errorf("设置思源文档属性失败: %s", env.Msg)
	}
	return nil
}

// BlockExists reports whether blockID currently exists in SiYuan.
func (c *Client) BlockExists(ctx context.Context, blockID string) (bool, error) {
	if strings.TrimSpace(blockID) == "" {
		return false, nil
	}
	env, err := c.postJSON(ctx, "/api/attr/getBlockAttrs", map[string]any{
		"id": blockID,
	})
	if err != nil {
		return false, err
	}
	return env.Code == 0, nil
}

// AppendBlock appends a Markdown block inside an existing SiYuan document without overwriting prior content.
func (c *Client) AppendBlock(ctx context.Context, parentID, markdown string) error {
	env, err := c.postJSON(ctx, "/api/block/appendBlock", map[string]any{
		"dataType": "markdown",
		"data":     markdown,
		"parentID": parentID,
	})
	if err != nil {
		return err
	}
	if env.Code != 0 {
		return fmt.Errorf("追加思源文档内容失败: %s", env.Msg)
	}
	return nil
}

// UploadAsset uploads a binary asset into SiYuan's assets directory and returns its relative path.
func (c *Client) UploadAsset(ctx context.Context, filename string, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("assetsDirPath", "/assets/"); err != nil {
		return "", err
	}
	fw, err := mw.CreateFormFile("file[]", filename)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.baseURL+"/api/asset/upload", &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Token "+c.apiToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", errors.New("思源笔记资源上传鉴权失败")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("思源资源上传返回状态码 %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", err
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", errors.New("无法解析思源资源上传响应")
	}
	if env.Code != 0 {
		return "", fmt.Errorf("上传资源到思源失败: %s", env.Msg)
	}
	var uploadData struct {
		SuccMap map[string]string `json:"succMap"`
	}
	if err := json.Unmarshal(env.Data, &uploadData); err != nil {
		return "", errors.New("解析思源上传结果失败")
	}
	if mapped, ok := uploadData.SuccMap[filename]; ok && strings.TrimSpace(mapped) != "" {
		return strings.TrimSpace(mapped), nil
	}
	for _, mapped := range uploadData.SuccMap {
		if strings.TrimSpace(mapped) != "" {
			return strings.TrimSpace(mapped), nil
		}
	}
	return "", errors.New("思源未返回上传资源路径")
}
