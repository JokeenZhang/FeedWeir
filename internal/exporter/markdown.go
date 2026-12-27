package exporter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/feedweir/feedweir/internal/db"
	"github.com/feedweir/feedweir/internal/httputil"
	"golang.org/x/net/html"
)

// MarkdownAssetMode controls how media URLs inside HTML/Markdown are emitted.
type MarkdownAssetMode string

const (
	// AssetModeZipRelative rewrites /api/media/asset/ to ../assets/ for offline ZIP archives.
	AssetModeZipRelative MarkdownAssetMode = "zip_relative"
	// AssetModePortableStrip strips internal/proxied/signed/private media URLs for clipboard and standalone .md export.
	AssetModePortableStrip MarkdownAssetMode = "portable_strip"
)

// MarkdownRenderMode controls whether the exported Markdown includes article body or only highlights/notes.
type MarkdownRenderMode string

const (
	// MarkdownModeFull exports frontmatter, article body, and highlights/notes.
	MarkdownModeFull MarkdownRenderMode = "full"
	// MarkdownModeHighlights exports frontmatter, title, and highlights/notes only.
	MarkdownModeHighlights MarkdownRenderMode = "highlights"
)

// MarkdownOptions configures RenderEntryMarkdown behavior.
type MarkdownOptions struct {
	AssetMode MarkdownAssetMode
	Mode      MarkdownRenderMode
	UseUTC    bool
}

const defaultOfflineImagePlaceholder = "[图片：离线图片，见原文或便携归档 .zip]"

var (
	inlineURLRe       = regexp.MustCompile(`(?i)(?:https?|feedweir-media|feedweir|file)://[^\s<>()"'\]]+|(?:data|javascript|vbscript):[^\s<>()"'\]]+|/(?:api/media/(?:asset|proxy))[^\s<>()"'\]]*|\.\./assets/[^\s<>()"'\]]*`)
	fencedCodeBlockRe = regexp.MustCompile("(?s)```.*?```")
	inlineCodeSpanRe  = regexp.MustCompile("`[^`\n]+`")
	winReservedNames  = map[string]bool{
		"CON": true, "PRN": true, "AUX": true, "NUL": true,
		"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
		"COM6": true, "COM7": true, "COM8": true, "COM9": true,
		"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
		"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	}
)

func encodeYAMLString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return `""`
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func sanitizeSingleLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || isBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x200E || r == 0x200F || r == 0x061C
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func safeMarkdownExternalURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !httputil.IsPublicStaticURL(trimmed) {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	s := u.String()
	// Percent-encode delimiters that can break Markdown [label](url) syntax.
	replacer := strings.NewReplacer(
		"(", "%28",
		")", "%29",
		"[", "%5B",
		"]", "%5D",
		" ", "%20",
		"\t", "%09",
		"\n", "",
		"\r", "",
	)
	return replacer.Replace(s)
}

func safeUnescapeBestEffort(s string) string {
	cur := s
	for i := 0; i < 3; i++ {
		unesc, err := url.PathUnescape(cur)
		if err != nil || unesc == cur {
			break
		}
		cur = unesc
	}
	return cur
}

func hasSignedMediaQuery(raw string) bool {
	idx := strings.IndexByte(raw, '?')
	if idx < 0 {
		return false
	}
	queryPart := raw[idx+1:]
	if hashIdx := strings.IndexByte(queryPart, '#'); hashIdx >= 0 {
		queryPart = queryPart[:hashIdx]
	}
	vals, err := url.ParseQuery(queryPart)
	if err != nil {
		lower := strings.ToLower(queryPart)
		return strings.Contains(lower, "sig=") ||
			(strings.Contains(lower, "uid=") && strings.Contains(lower, "exp="))
	}
	var hasSig, hasUID, hasExp bool
	for k := range vals {
		switch strings.ToLower(k) {
		case "sig":
			hasSig = true
		case "uid":
			hasUID = true
		case "exp":
			hasExp = true
		}
	}
	return hasSig || (hasUID && hasExp)
}

func isDisallowedPortableURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	unescLower := strings.ToLower(safeUnescapeBestEffort(trimmed))

	for _, candidate := range []string{lower, unescLower} {
		if strings.HasPrefix(candidate, "data:") ||
			strings.HasPrefix(candidate, "file:") ||
			strings.HasPrefix(candidate, "javascript:") ||
			strings.HasPrefix(candidate, "vbscript:") ||
			strings.HasPrefix(candidate, "feedweir-media://") ||
			strings.HasPrefix(candidate, "feedweir://") ||
			strings.Contains(candidate, "/api/media/asset/") ||
			strings.Contains(candidate, "/api/media/proxy") ||
			strings.HasPrefix(candidate, "../assets/") ||
			strings.Contains(candidate, "/assets/") && strings.HasPrefix(candidate, "..") {
			return true
		}
	}
	if hasSignedMediaQuery(trimmed) || hasSignedMediaQuery(safeUnescapeBestEffort(trimmed)) {
		return true
	}
	// Disallow relative links, loopback, RFC1918, link-local, *.local, and internal hostnames.
	return !httputil.IsPublicStaticURL(trimmed)
}

func imagePlaceholder(alt string) string {
	cleanAlt := sanitizeSingleLine(alt)
	if cleanAlt != "" {
		return "[图片：" + cleanAlt + "]"
	}
	return defaultOfflineImagePlaceholder
}

func getAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val, true
		}
	}
	return "", false
}

func removeAttrs(n *html.Node, keys ...string) {
	if len(n.Attr) == 0 {
		return
	}
	filtered := n.Attr[:0]
	for _, a := range n.Attr {
		drop := false
		for _, k := range keys {
			if strings.EqualFold(a.Key, k) {
				drop = true
				break
			}
		}
		if !drop {
			filtered = append(filtered, a)
		}
	}
	n.Attr = filtered
}

func isInCodeSubtree(n *html.Node) bool {
	for cur := n.Parent; cur != nil; cur = cur.Parent {
		if cur.Type == html.ElementNode && (cur.Data == "pre" || cur.Data == "code") {
			return true
		}
	}
	return false
}

func replaceNodeWithText(parent, target *html.Node, text string) {
	parent.InsertBefore(&html.Node{
		Type: html.TextNode,
		Data: text,
	}, target)
	parent.RemoveChild(target)
}

func unwrapNode(parent, target *html.Node) {
	for target.FirstChild != nil {
		child := target.FirstChild
		target.RemoveChild(child)
		parent.InsertBefore(child, target)
	}
	parent.RemoveChild(target)
}

func stripPortableHTML(rawHTML string) string {
	trimmed := strings.TrimSpace(rawHTML)
	if trimmed == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(trimmed))
	if err != nil {
		return stripInlineDisallowedURLs(trimmed)
	}

	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for child := n.FirstChild; child != nil; {
			next := child.NextSibling
			if child.Type == html.ElementNode && !isInCodeSubtree(child) {
				switch strings.ToLower(child.Data) {
				case "img":
					src, _ := getAttr(child, "src")
					alt, _ := getAttr(child, "alt")
					removeAttrs(child, "srcset", "data-orig-src", "data-src", "data-original", "data-lazy-src", "data-actualsrc")
					if strings.TrimSpace(src) == "" || isDisallowedPortableURL(src) {
						replaceNodeWithText(n, child, imagePlaceholder(alt))
						child = next
						continue
					}
				case "source":
					src, hasSrc := getAttr(child, "src")
					srcset, hasSrcset := getAttr(child, "srcset")
					if (hasSrc && isDisallowedPortableURL(src)) || (hasSrcset && srcsetContainsDisallowed(srcset)) {
						n.RemoveChild(child)
						child = next
						continue
					}
				case "video", "audio":
					if poster, ok := getAttr(child, "poster"); ok && isDisallowedPortableURL(poster) {
						removeAttrs(child, "poster")
					}
					if src, ok := getAttr(child, "src"); ok && isDisallowedPortableURL(src) {
						removeAttrs(child, "src")
					}
					removeAttrs(child, "srcset")
				case "a":
					if href, ok := getAttr(child, "href"); ok && isDisallowedPortableURL(href) {
						walk(child)
						unwrapNode(n, child)
						child = next
						continue
					}
				}
			}
			walk(child)
			child = next
		}
	}
	walk(doc)

	var body *html.Node
	var findBody func(n *html.Node)
	findBody = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "body" {
			body = n
			return
		}
		for c := n.FirstChild; c != nil && body == nil; c = c.NextSibling {
			findBody(c)
		}
	}
	findBody(doc)
	if body == nil {
		return stripInlineDisallowedURLs(trimmed)
	}
	var out bytes.Buffer
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		_ = html.Render(&out, c)
	}
	return out.String()
}

func srcsetContainsDisallowed(srcset string) bool {
	parts := strings.Split(srcset, ",")
	for _, p := range parts {
		fields := strings.Fields(p)
		if len(fields) > 0 && isDisallowedPortableURL(fields[0]) {
			return true
		}
	}
	return false
}

func stripPlainDisallowedURLs(text string) string {
	return inlineURLRe.ReplaceAllStringFunc(text, func(match string) string {
		if isDisallowedPortableURL(match) {
			return "[已省略站内/私网链接]"
		}
		return match
	})
}

// stripInlineDisallowedURLs redacts disallowed URLs outside fenced and inline Markdown code spans.
func stripInlineDisallowedURLs(text string) string {
	if text == "" {
		return ""
	}
	type segment struct {
		raw string
	}
	var placeholders []segment
	counter := 0
	protect := func(re *regexp.Regexp, s string) string {
		return re.ReplaceAllStringFunc(s, func(tok string) string {
			key := fmt.Sprintf("\x00FWC%d\x00", counter)
			counter++
			placeholders = append(placeholders, segment{raw: tok})
			return key
		})
	}
	work := protect(fencedCodeBlockRe, text)
	work = protect(inlineCodeSpanRe, work)
	work = stripPlainDisallowedURLs(work)
	for i := len(placeholders) - 1; i >= 0; i-- {
		key := fmt.Sprintf("\x00FWC%d\x00", i)
		work = strings.Replace(work, key, placeholders[i].raw, 1)
	}
	return work
}

func viewModeBadge(viewMode string) string {
	switch strings.ToLower(strings.TrimSpace(viewMode)) {
	case "fulltext":
		return "[提取全文]"
	case "feed":
		return "[RSS原文]"
	default:
		return ""
	}
}

func formatIndentedNoteLines(text, firstPrefix, contIndent string) string {
	norm := strings.TrimSpace(normalizeNewlines(text))
	if norm == "" {
		return ""
	}
	lines := strings.Split(norm, "\n")
	var b strings.Builder
	b.WriteString(firstPrefix)
	b.WriteString(lines[0])
	b.WriteByte('\n')
	for _, ln := range lines[1:] {
		if strings.TrimSpace(ln) == "" {
			b.WriteString(contIndent)
			b.WriteByte('\n')
			continue
		}
		b.WriteString(contIndent)
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	return b.String()
}

func writePortableAnnotationBlock(b *strings.Builder, a db.EntryAnnotation, useUTC bool) {
	if badge := viewModeBadge(a.ViewMode); badge != "" {
		b.WriteString(badge)
		b.WriteByte('\n')
	}
	quoteClean := stripInlineDisallowedURLs(db.FormatEntryMentionsReadable(strings.TrimSpace(normalizeNewlines(a.QuoteText))))
	if quoteClean != "" {
		for _, ln := range strings.Split(quoteClean, "\n") {
			b.WriteString("> ")
			b.WriteString(ln)
			b.WriteByte('\n')
		}
	}
	if len(a.Comments) > 0 {
		if len(a.Comments) == 1 {
			txt := stripInlineDisallowedURLs(db.FormatEntryMentionsReadable(a.Comments[0].Content))
			if note := formatIndentedNoteLines(txt, "- 笔记：", "  "); note != "" {
				b.WriteByte('\n')
				b.WriteString(note)
			}
		} else {
			b.WriteString("\n- 笔记时间线：\n")
			for _, c := range a.Comments {
				txt := stripInlineDisallowedURLs(db.FormatEntryMentionsReadable(c.Content))
				ts := c.CreatedAt.Local().Format("2006-01-02 15:04")
				if useUTC {
					ts = c.CreatedAt.UTC().Format("2006-01-02 15:04 UTC")
				}
				if line := formatIndentedNoteLines(txt, fmt.Sprintf("  - [%s] ", ts), "    "); line != "" {
					b.WriteString(line)
				}
			}
		}
	} else if noteRaw := strings.TrimSpace(a.Note); noteRaw != "" {
		txt := stripInlineDisallowedURLs(db.FormatEntryMentionsReadable(noteRaw))
		if note := formatIndentedNoteLines(txt, "- 笔记：", "  "); note != "" {
			b.WriteByte('\n')
			b.WriteString(note)
		}
	}
	b.WriteByte('\n')
}

// RenderEntryMarkdown renders a single entry and its annotations as Markdown.
// Use AssetModeZipRelative + MarkdownModeFull + UseUTC:false to preserve legacy ZIP archive output verbatim.
func RenderEntryMarkdown(e db.Entry, anns []db.EntryAnnotation, opts MarkdownOptions) string {
	if opts.AssetMode == "" {
		opts.AssetMode = AssetModeZipRelative
	}
	if opts.Mode == "" {
		opts.Mode = MarkdownModeFull
	}
	if opts.AssetMode == AssetModeZipRelative && opts.Mode == MarkdownModeFull && !opts.UseUTC {
		return renderEntryMarkdownZipLegacy(e, anns)
	}

	safeTitle := sanitizeSingleLine(e.Title)
	if safeTitle == "" {
		safeTitle = "无标题文章"
	}
	safeSource := sanitizeSingleLine(e.FeedTitle)
	safeAuthor := sanitizeSingleLine(e.Author)
	safeURL := safeMarkdownExternalURL(e.URL)

	tagEncoded := make([]string, 0, len(e.Tags))
	for _, t := range e.Tags {
		tagEncoded = append(tagEncoded, encodeYAMLString(sanitizeSingleLine(t.Name)))
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + encodeYAMLString(safeTitle) + "\n")
	b.WriteString("source: " + encodeYAMLString(safeSource) + "\n")
	if safeAuthor != "" {
		b.WriteString("author: " + encodeYAMLString(safeAuthor) + "\n")
	}
	if safeURL != "" {
		b.WriteString("url: " + encodeYAMLString(safeURL) + "\n")
	}
	if !e.PublishedAt.IsZero() {
		ts := e.PublishedAt.UTC().Format(time.RFC3339)
		b.WriteString("published_at: " + encodeYAMLString(ts) + "\n")
	}
	b.WriteString(fmt.Sprintf("read_later: %t\n", e.IsReadLater))
	b.WriteString(fmt.Sprintf("has_fulltext: %t\n", e.HasFulltext))
	b.WriteString(fmt.Sprintf("tags: [%s]\n", strings.Join(tagEncoded, ", ")))
	b.WriteString("---\n\n")
	b.WriteString("# " + safeTitle + "\n\n")
	if safeURL != "" {
		b.WriteString(fmt.Sprintf("> 原文链接：[%s](%s)\n\n", safeURL, safeURL))
	}

	if opts.Mode == MarkdownModeFull {
		htmlBody := e.ContentHTML
		if e.HasFulltext && strings.TrimSpace(e.FulltextHTML) != "" {
			htmlBody = e.FulltextHTML
		}
		var mdBody string
		if opts.AssetMode == AssetModePortableStrip {
			cleanedHTML := stripPortableHTML(htmlBody)
			if converted, err := htmltomarkdown.ConvertString(cleanedHTML); err == nil && strings.TrimSpace(converted) != "" {
				mdBody = stripInlineDisallowedURLs(converted)
			} else {
				mdBody = stripInlineDisallowedURLs(e.Summary)
			}
		} else {
			rewritten := strings.ReplaceAll(htmlBody, "/api/media/asset/", "../assets/")
			if converted, err := htmltomarkdown.ConvertString(rewritten); err == nil && strings.TrimSpace(converted) != "" {
				mdBody = converted
			} else {
				mdBody = e.Summary
			}
		}
		if trimmed := strings.TrimSpace(mdBody); trimmed != "" {
			b.WriteString(trimmed)
			b.WriteByte('\n')
		}
	} else {
		if len(anns) == 0 {
			b.WriteString("> 暂无划线或笔记\n")
			return b.String()
		}
	}

	if len(anns) > 0 {
		if opts.Mode == MarkdownModeFull {
			b.WriteString("\n## 划线与笔记\n\n")
		}
		for _, a := range anns {
			writePortableAnnotationBlock(&b, a, opts.UseUTC)
		}
	}
	return b.String()
}

// renderEntryMarkdownZipLegacy preserves exact historical output for full portable ZIP exports.
func renderEntryMarkdownZipLegacy(e db.Entry, anns []db.EntryAnnotation) string {
	htmlBody := e.ContentHTML
	if e.HasFulltext && strings.TrimSpace(e.FulltextHTML) != "" {
		htmlBody = e.FulltextHTML
	}
	htmlBody = strings.ReplaceAll(htmlBody, "/api/media/asset/", "../assets/")

	mdBody, err := htmltomarkdown.ConvertString(htmlBody)
	if err != nil || strings.TrimSpace(mdBody) == "" {
		mdBody = e.Summary
	}

	var tagNames []string
	for _, t := range e.Tags {
		tagNames = append(tagNames, fmt.Sprintf("%q", t.Name))
	}

	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString(fmt.Sprintf("title: %q\n", e.Title))
	b.WriteString(fmt.Sprintf("source: %q\n", e.FeedTitle))
	if e.Author != "" {
		b.WriteString(fmt.Sprintf("author: %q\n", e.Author))
	}
	if e.URL != "" {
		b.WriteString(fmt.Sprintf("url: %q\n", e.URL))
	}
	b.WriteString(fmt.Sprintf("published_at: %q\n", e.PublishedAt.UTC().Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("read_later: %t\n", e.IsReadLater))
	b.WriteString(fmt.Sprintf("has_fulltext: %t\n", e.HasFulltext))
	b.WriteString(fmt.Sprintf("tags: [%s]\n", strings.Join(tagNames, ", ")))
	b.WriteString("---\n\n")
	b.WriteString("# " + e.Title + "\n\n")
	if e.URL != "" {
		b.WriteString(fmt.Sprintf("> 原文链接：[%s](%s)\n\n", e.URL, e.URL))
	}
	b.WriteString(strings.TrimSpace(mdBody))
	b.WriteString("\n")
	if len(anns) > 0 {
		b.WriteString("\n## 划线与笔记\n\n")
		for _, a := range anns {
			lines := strings.Split(strings.TrimSpace(a.QuoteText), "\n")
			for _, ln := range lines {
				b.WriteString("> " + ln + "\n")
			}
			if len(a.Comments) > 0 {
				if len(a.Comments) == 1 {
					if c := strings.TrimSpace(a.Comments[0].Content); c != "" {
						b.WriteString("\n- 笔记：" + c + "\n")
					}
				} else {
					b.WriteString("\n- 笔记时间线：\n")
					for _, c := range a.Comments {
						if txt := strings.TrimSpace(c.Content); txt != "" {
							b.WriteString(fmt.Sprintf("  - [%s] %s\n", c.CreatedAt.Local().Format("2006-01-02 15:04"), txt))
						}
					}
				}
			} else if note := strings.TrimSpace(a.Note); note != "" {
				b.WriteString("\n- 笔记：" + note + "\n")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// RenderAnnotationsDigestMarkdown renders a snapshot of user annotations grouped by article
// ordered by each group's latest updated_at descending.
func RenderAnnotationsDigestMarkdown(items []db.EntryAnnotationItem, query string, truncated bool, limit int) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + encodeYAMLString("划线与笔记") + "\n")
	b.WriteString("exported_at: " + encodeYAMLString(time.Now().UTC().Format(time.RFC3339)) + "\n")
	b.WriteString(fmt.Sprintf("count: %d\n", len(items)))
	b.WriteString(fmt.Sprintf("truncated: %t\n", truncated))
	b.WriteString("---\n\n")
	b.WriteString("# 划线与笔记\n\n")

	if len(items) == 0 {
		if strings.TrimSpace(query) != "" {
			b.WriteString("> 暂无匹配的划线或笔记\n")
		} else {
			b.WriteString("> 暂无划线或笔记\n")
		}
		return b.String()
	}

	type group struct {
		entryID   int64
		title     string
		feedTitle string
		url       string
		latestAt  time.Time
		anns      []db.EntryAnnotation
	}
	groupMap := make(map[int64]*group)
	groups := make([]*group, 0)
	for _, item := range items {
		g, ok := groupMap[item.EntryID]
		if !ok {
			title := sanitizeSingleLine(item.EntryTitle)
			if title == "" {
				title = fmt.Sprintf("文章 #%d", item.EntryID)
			}
			g = &group{
				entryID:   item.EntryID,
				title:     title,
				feedTitle: sanitizeSingleLine(item.FeedTitle),
				url:       safeMarkdownExternalURL(item.EntryURL),
				latestAt:  item.UpdatedAt,
			}
			groupMap[item.EntryID] = g
			groups = append(groups, g)
		}
		if item.UpdatedAt.After(g.latestAt) {
			g.latestAt = item.UpdatedAt
		}
		g.anns = append(g.anns, item.EntryAnnotation)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		if !groups[i].latestAt.Equal(groups[j].latestAt) {
			return groups[i].latestAt.After(groups[j].latestAt)
		}
		return groups[i].entryID > groups[j].entryID
	})

	for _, g := range groups {
		b.WriteString("## " + g.title + "\n\n")
		var meta []string
		if g.feedTitle != "" {
			meta = append(meta, "来源："+g.feedTitle)
		}
		if g.url != "" {
			meta = append(meta, fmt.Sprintf("原文：[%s](%s)", g.url, g.url))
		}
		if len(meta) > 0 {
			b.WriteString("> " + strings.Join(meta, " · ") + "\n\n")
		}
		for _, a := range g.anns {
			writePortableAnnotationBlock(&b, a, true)
		}
	}

	if truncated {
		if limit <= 0 {
			limit = 2000
		}
		b.WriteString(fmt.Sprintf("> 提示：已达单次导出上限（最多 %d 条），仅导出最近 %d 条划线与笔记。\n", limit, limit))
	}
	return b.String()
}

// SanitizeDownloadFilename produces a safe .md filename stripping control/bidi chars, path separators, and Windows reserved names.
func SanitizeDownloadFilename(raw, fallback string) string {
	stripExt := func(s string) string {
		lower := strings.ToLower(s)
		if strings.HasSuffix(lower, ".md") {
			return s[:len(s)-3]
		}
		return s
	}
	cleanStem := func(s string) string {
		var b strings.Builder
		b.Grow(len(s))
		for _, r := range strings.TrimSpace(stripExt(s)) {
			if r < 0x20 || r == 0x7f || isBidiControl(r) {
				continue
			}
			switch r {
			case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
				b.WriteByte('_')
			default:
				if unicode.IsSpace(r) {
					b.WriteByte('_')
				} else {
					b.WriteRune(r)
				}
			}
		}
		stem := strings.Trim(b.String(), "._- ")
		for strings.Contains(stem, "__") {
			stem = strings.ReplaceAll(stem, "__", "_")
		}
		runes := []rune(stem)
		if len(runes) > 60 {
			stem = strings.Trim(string(runes[:60]), "._- ")
		}
		if stem != "" && winReservedNames[strings.ToUpper(stem)] {
			stem = "_" + stem
		}
		return stem
	}
	stem := cleanStem(raw)
	if stem == "" {
		stem = cleanStem(fallback)
	}
	if stem == "" {
		stem = "feedweir-export"
	}
	return stem + ".md"
}

// FormatAttachmentDisposition returns a Content-Disposition header with both an ASCII fallback filename and an RFC 5987 UTF-8 filename*.
func FormatAttachmentDisposition(asciiFallback, utf8Name string) string {
	safeUTF8 := SanitizeDownloadFilename(utf8Name, asciiFallback)
	var asciiBuf strings.Builder
	for _, r := range strings.TrimSuffix(asciiFallback, ".md") {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			asciiBuf.WriteRune(r)
		}
	}
	asciiStem := asciiBuf.String()
	if asciiStem == "" || winReservedNames[strings.ToUpper(asciiStem)] {
		asciiStem = "feedweir-export"
	}
	asciiFile := asciiStem + ".md"
	encodedUTF8 := strings.ReplaceAll(url.QueryEscape(safeUTF8), "+", "%20")
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFile, encodedUTF8)
}

// ConvertHTMLToMarkdown converts raw HTML to trimmed Markdown using the shared html-to-markdown pipeline.
func ConvertHTMLToMarkdown(htmlBody string) (string, error) {
	if strings.TrimSpace(htmlBody) == "" {
		return "", nil
	}
	md, err := htmltomarkdown.ConvertString(htmlBody)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(md), nil
}
