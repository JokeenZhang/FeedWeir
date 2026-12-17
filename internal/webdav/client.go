package webdav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/feedweir/feedweir/internal/applog"
	"github.com/feedweir/feedweir/internal/httputil"
)

// ClientConfig holds connection settings for a user's WebDAV target.
type ClientConfig struct {
	URL          string
	Username     string
	Password     string
	Path         string
	ProxyURL     string
	AllowPrivate bool
}

// RemoteFile describes a FeedWeir backup file stored on WebDAV.
type RemoteFile struct {
	Name       string    `json:"name"`
	Mode       string    `json:"mode"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// Client communicates with a standard WebDAV server (PROPFIND/MKCOL/PUT/GET/DELETE).
type Client struct {
	baseURL    string
	remotePath string
	username   string
	password   string
	httpClient *http.Client
}

// NormalizeRemotePath cleans a WebDAV subpath and rejects traversal segments.
func NormalizeRemotePath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsAny(trimmed, "\r\n\x00\\") {
		return "", errors.New("WebDAV 目录包含非法字符")
	}
	parts := strings.Split(trimmed, "/")
	var clean []string
	for _, seg := range parts {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", errors.New("WebDAV 目录不能包含相对路径段")
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "", nil
	}
	return "/" + strings.Join(clean, "/"), nil
}

// NewClient validates cfg against SSRF rules and constructs a WebDAV Client.
func NewClient(cfg ClientConfig) (*Client, error) {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, errors.New("请先填写 WebDAV 地址")
	}
	var (
		parsed *url.URL
		err    error
	)
	if strings.TrimSpace(cfg.ProxyURL) != "" {
		parsed, err = httputil.ValidateURLForProxy(rawURL, cfg.AllowPrivate)
	} else {
		parsed, err = httputil.ValidateURL(rawURL, cfg.AllowPrivate)
	}
	if err != nil {
		return nil, fmt.Errorf("WebDAV 地址无效或被安全策略拦截: %w", err)
	}
	cleanBase := *parsed
	cleanBase.RawQuery = ""
	cleanBase.ForceQuery = false
	cleanBase.Fragment = ""
	cleanBase.Path = strings.TrimRight(cleanBase.Path, "/")

	normPath, err := NormalizeRemotePath(cfg.Path)
	if err != nil {
		return nil, err
	}
	hc, err := httputil.NewClient(httputil.ClientOptions{
		ProxyURL:       cfg.ProxyURL,
		Timeout:        15 * time.Minute,
		AllowPrivateIP: cfg.AllowPrivate,
	})
	if err != nil {
		return nil, err
	}
	return &Client{
		baseURL:    strings.TrimRight(cleanBase.String(), "/"),
		remotePath: normPath,
		username:   strings.TrimSpace(cfg.Username),
		password:   cfg.Password,
		httpClient: hc,
	}, nil
}

func (c *Client) dirURLForSegments(segs []string) string {
	if len(segs) == 0 {
		return c.baseURL + "/"
	}
	escaped := make([]string, len(segs))
	for i, s := range segs {
		escaped[i] = url.PathEscape(s)
	}
	return c.baseURL + "/" + strings.Join(escaped, "/") + "/"
}

func (c *Client) targetDirURL() string {
	if c.remotePath == "" {
		return c.baseURL + "/"
	}
	segs := strings.Split(strings.TrimPrefix(c.remotePath, "/"), "/")
	return c.dirURLForSegments(segs)
}

func (c *Client) targetFileURL(filename string) (string, error) {
	if !IsValidBackupFilename(filename) {
		return "", fmt.Errorf("非法的备份文件名: %s", filename)
	}
	return c.targetDirURL() + url.PathEscape(filename), nil
}

func (c *Client) applyAuth(req *http.Request) {
	if c.username != "" || c.password != "" {
		req.SetBasicAuth(c.username, c.password)
	}
}

const propfindDirXML = `<?xml version="1.0" encoding="utf-8"?><D:propfind xmlns:D="DAV:"><D:prop><D:resourcetype/><D:getcontentlength/><D:getlastmodified/></D:prop></D:propfind>`

// TestConnection verifies WebDAV endpoint reachability and authentication credentials.
func (c *Client) TestConnection(ctx context.Context) error {
	testURL := c.baseURL + "/"
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", testURL, strings.NewReader(propfindDirXML))
	if err != nil {
		return err
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("连接 WebDAV 失败: %s", applog.RedactError(err))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode == http.StatusMethodNotAllowed {
		optReq, optErr := http.NewRequestWithContext(ctx, http.MethodOptions, testURL, nil)
		if optErr != nil {
			return optErr
		}
		c.applyAuth(optReq)
		optResp, optDoErr := c.httpClient.Do(optReq)
		if optDoErr != nil {
			return fmt.Errorf("连接 WebDAV 失败: %s", applog.RedactError(optDoErr))
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(optResp.Body, 4096))
		optResp.Body.Close()
		resp.StatusCode = optResp.StatusCode
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("WebDAV 认证失败（HTTP %d），请检查用户名或密码", resp.StatusCode)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("WebDAV 地址不存在（HTTP 404），请检查基础地址")
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return fmt.Errorf("WebDAV 返回异常状态 HTTP %d", resp.StatusCode)
	}
	return nil
}

// EnsureDir creates each segment of remotePath via MKCOL if it does not yet exist.
func (c *Client) EnsureDir(ctx context.Context) error {
	if c.remotePath == "" {
		return nil
	}
	segs := strings.Split(strings.TrimPrefix(c.remotePath, "/"), "/")
	for i := range segs {
		dirURL := c.dirURLForSegments(segs[:i+1])
		req, err := http.NewRequestWithContext(ctx, "MKCOL", dirURL, nil)
		if err != nil {
			return err
		}
		c.applyAuth(req)
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("创建 WebDAV 目录失败: %s", applog.RedactError(err))
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
		resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusNoContent,
			http.StatusMovedPermanently, http.StatusFound, http.StatusMethodNotAllowed:
			// Directory created or already exists.
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("WebDAV 目录创建权限不足（HTTP %d）", resp.StatusCode)
		default:
			// Check whether the collection already exists when a server returns 409/400/500 on existing MKCOL.
			if exists, _ := c.dirExists(ctx, dirURL); exists {
				continue
			}
			return fmt.Errorf("创建 WebDAV 目录 %s 失败（HTTP %d）", segs[i], resp.StatusCode)
		}
	}
	return nil
}

func (c *Client) dirExists(ctx context.Context, dirURL string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", dirURL, strings.NewReader(propfindDirXML))
	if err != nil {
		return false, err
	}
	req.Header.Set("Depth", "0")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	c.applyAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300, nil
}

// ListFiles lists FeedWeir backup files in the configured WebDAV directory, newest first.
func (c *Client) ListFiles(ctx context.Context) ([]RemoteFile, error) {
	req, err := http.NewRequestWithContext(ctx, "PROPFIND", c.targetDirURL(), strings.NewReader(propfindDirXML))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取 WebDAV 文件列表失败: %s", applog.RedactError(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return []RemoteFile{}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("WebDAV 认证失败（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("读取 WebDAV 文件列表失败（HTTP %d）", resp.StatusCode)
	}

	rawXML, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	return parsePropfindResponses(rawXML)
}

// Upload uploads a backup file to the target WebDAV directory.
func (c *Client) Upload(ctx context.Context, filename, contentType string, body io.Reader, size int64) error {
	fileURL, err := c.targetFileURL(filename)
	if err != nil {
		return err
	}
	if err := c.EnsureDir(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, fileURL, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if size >= 0 {
		req.ContentLength = size
	}
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("上传 WebDAV 备份失败: %s", applog.RedactError(err))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("WebDAV 上传认证失败（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("上传 WebDAV 备份失败（HTTP %d）", resp.StatusCode)
	}
	return nil
}

func (c *Client) openDownloadStream(ctx context.Context, filename string) (io.ReadCloser, error) {
	fileURL, err := c.targetFileURL(filename)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, err
	}
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载 WebDAV 备份失败: %s", applog.RedactError(err))
	}

	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, errors.New("云端备份文件不存在")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		resp.Body.Close()
		return nil, fmt.Errorf("WebDAV 下载认证失败（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("下载 WebDAV 备份失败（HTTP %d）", resp.StatusCode)
	}
	return resp.Body, nil
}

// Download downloads filename from the configured WebDAV directory up to maxBytes.
func (c *Client) Download(ctx context.Context, filename string, maxBytes int64) ([]byte, error) {
	body, err := c.openDownloadStream(ctx, filename)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("备份文件超过最大限制 (%d MB)", maxBytes/(1024*1024))
	}
	return data, nil
}

// DownloadToFile streams filename from WebDAV directly into dst up to maxBytes and rewinds dst to offset 0.
func (c *Client) DownloadToFile(ctx context.Context, filename string, dst *os.File, maxBytes int64) (int64, error) {
	if dst == nil {
		return 0, errors.New("destination file is nil")
	}
	body, err := c.openDownloadStream(ctx, filename)
	if err != nil {
		return 0, err
	}
	defer body.Close()

	written, err := io.Copy(dst, io.LimitReader(body, maxBytes+1))
	if err != nil {
		return 0, err
	}
	if written > maxBytes {
		return 0, fmt.Errorf("备份文件超过最大限制 (%d MB)", maxBytes/(1024*1024))
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	return written, nil
}

// Delete removes filename from the configured WebDAV directory.
func (c *Client) Delete(ctx context.Context, filename string) error {
	fileURL, err := c.targetFileURL(filename)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, fileURL, nil)
	if err != nil {
		return err
	}
	c.applyAuth(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("删除 WebDAV 文件失败: %s", applog.RedactError(err))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("删除 WebDAV 文件失败（HTTP %d）", resp.StatusCode)
	}
	return nil
}

func parsePropfindResponses(rawXML []byte) ([]RemoteFile, error) {
	dec := xml.NewDecoder(bytes.NewReader(rawXML))
	type parsedResp struct {
		href         string
		sizeRaw      string
		size         int64
		modifiedRaw  string
		isCollection bool
	}

	var items []parsedResp
	var cur *parsedResp
	inResourceType := false
	curField := ""

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("解析 WebDAV XML 响应失败: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if name == "response" {
				cur = &parsedResp{}
				curField = ""
				inResourceType = false
			} else if cur != nil {
				switch name {
				case "resourcetype":
					inResourceType = true
				case "collection":
					if inResourceType {
						cur.isCollection = true
					}
				case "href", "getcontentlength", "getlastmodified":
					curField = name
				}
			}
		case xml.CharData:
			if cur != nil && curField != "" {
				s := string(t)
				switch curField {
				case "href":
					cur.href += s
				case "getcontentlength":
					cur.sizeRaw += s
				case "getlastmodified":
					cur.modifiedRaw += s
				}
			}
		case xml.EndElement:
			name := strings.ToLower(t.Name.Local)
			if cur != nil {
				switch name {
				case "response":
					items = append(items, *cur)
					cur = nil
					curField = ""
					inResourceType = false
				case "resourcetype":
					inResourceType = false
				case "href", "getcontentlength", "getlastmodified":
					if curField == name {
						switch name {
						case "href":
							cur.href = strings.TrimSpace(cur.href)
						case "getcontentlength":
							if sz, pErr := strconv.ParseInt(strings.TrimSpace(cur.sizeRaw), 10, 64); pErr == nil && sz >= 0 {
								cur.size = sz
							}
						case "getlastmodified":
							cur.modifiedRaw = strings.TrimSpace(cur.modifiedRaw)
						}
						curField = ""
					}
				}
			}
		}
	}

	out := []RemoteFile{}
	seen := make(map[string]bool)
	for _, it := range items {
		if it.isCollection {
			continue
		}
		rawHref := strings.TrimSpace(it.href)
		if rawHref == "" || strings.HasSuffix(rawHref, "/") {
			continue
		}
		if u, uErr := url.Parse(rawHref); uErr == nil && u.Path != "" {
			rawHref = u.Path
		}
		base := path.Base(strings.TrimRight(rawHref, "/"))
		if unescaped, uErr := url.PathUnescape(base); uErr == nil {
			base = unescaped
		}
		if !IsValidBackupFilename(base) || seen[base] {
			continue
		}
		seen[base] = true

		modTime := parseWebDAVTime(it.modifiedRaw)
		mode := "profile"
		if strings.HasPrefix(base, "feedweir-db-") {
			mode = "db"
		} else if strings.HasPrefix(base, "feedweir-full-") || strings.HasSuffix(strings.ToLower(base), ".zip") {
			mode = "full"
		}
		out = append(out, RemoteFile{
			Name:       base,
			Mode:       mode,
			Size:       it.size,
			ModifiedAt: modTime,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if !out[i].ModifiedAt.Equal(out[j].ModifiedAt) {
			return out[i].ModifiedAt.After(out[j].ModifiedAt)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

func parseWebDAVTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := http.ParseTime(s); err == nil {
		return t.UTC()
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
