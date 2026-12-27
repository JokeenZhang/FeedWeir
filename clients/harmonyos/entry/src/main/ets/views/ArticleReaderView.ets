import { webview } from '@kit.ArkWeb';
import { DividerMode, hdsMaterial, HdsTabs, HdsTabsFloatingStyle } from '@kit.UIDesignKit';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { HeaderGradientBlurOverlay } from '../components/HeaderGradientBlurOverlay';
import { PageHeader } from '../components/PageHeader';
import { AnnotationColor, AnnotationComment, Entry, EntryAnnotation, ReadMode, ReaderTheme } from '../model/Types';
import { AppController } from '../state/AppController';

const READER_VIRTUAL_URL = 'https://feedweir.local/reader.html';

interface InjectedAnnotationItem {
  id: number;
  view_mode: string;
  quote_text: string;
  color: string;
  note: string;
  comments_count: number;
  latest_comment: string;
}

class ReaderJsBridge {
  private onImages: (idx: number, rawUrlsJson: string) => void;
  private onLink: (url: string) => void;
  private onFeed: (feedId: number) => void;
  private onSelectAnnotation: (annotationId: number) => void;
  private onScrollProgress: (ratio: number) => void;

  constructor(
    onImages: (idx: number, rawUrlsJson: string) => void,
    onLink: (url: string) => void,
    onFeed: (feedId: number) => void,
    onSelectAnnotation: (annotationId: number) => void,
    onScrollProgress: (ratio: number) => void
  ) {
    this.onImages = onImages;
    this.onLink = onLink;
    this.onFeed = onFeed;
    this.onSelectAnnotation = onSelectAnnotation;
    this.onScrollProgress = onScrollProgress;
  }

  openImage(idx: number, rawUrlsJson: string): void {
    this.onImages(idx, rawUrlsJson);
  }

  openExternal(url: string): void {
    this.onLink(url);
  }

  openFeed(feedId: number): void {
    this.onFeed(feedId);
  }

  selectAnnotation(annotationId: number): void {
    this.onSelectAnnotation(annotationId);
  }

  reportScroll(ratio: number): void {
    this.onScrollProgress(ratio);
  }
}

@ComponentV2
export struct ArticleReaderView {
  @Param @Require controller: AppController;
  @Param showBack: boolean = false;
  @Param useNativeTitleBar: boolean = false;
  @Param nativeHeaderHeightVp: number = 0;
  @Event onBack: () => void = () => {};
  @Event onOpenPodcastSheet: () => void = () => {};
  @Event onJumpToFeed: (feedId: number) => void = () => {};

  @Local private typoSheetOpen: boolean = false;
  @Local private notesSheetOpen: boolean = false;
  @Local private showLoadingPill: boolean = false;

  @Local private newQuoteText: string = '';
  @Local private newNoteText: string = '';
  @Local private newColor: AnnotationColor = 'yellow';
  @Local private savingNote: boolean = false;

  @Local private activeCommentAnnId: number = 0;
  @Local private commentDraft: string = '';
  @Local private savingComment: boolean = false;
  @Local private editingCommentAnnId: number = 0;
  @Local private editingCommentId: number = 0;
  @Local private editCommentDraft: string = '';
  @Local private selectedAnnotationId: number = 0;
  private lastLoadedEntryId: number = 0;

  private webController: webview.WebviewController = new webview.WebviewController();
  private embedWebController: webview.WebviewController = new webview.WebviewController();
  private webReady: boolean = false;
  private embedReady: boolean = false;
  private renderedHtml: string = '<!doctype html><html><body></body></html>';
  private renderSeq: number = 0;
  private lastRenderedKey: string = '';
  private loadingTimerId: number = -1;

  private jsBridge: ReaderJsBridge = new ReaderJsBridge(
    (idx: number, rawUrlsJson: string) => {
      try {
        const urls = JSON.parse(rawUrlsJson) as string[];
        if (Array.isArray(urls)) {
          void this.controller.openLightboxFromReader(urls, idx);
        }
      } catch {
        // ignore invalid image array payload
      }
    },
    (href: string) => {
      this.controller.openExternalUrl(href);
    },
    (feedId: number) => {
      if (feedId > 0) {
        this.onJumpToFeed(feedId);
      }
    },
    (annotationId: number) => {
      this.selectedAnnotationId = annotationId;
      this.activeCommentAnnId = annotationId;
      if (this.controller.breakpoint === 'lg') {
        this.controller.notesPanelPinned = true;
      } else {
        this.notesSheetOpen = true;
      }
    },
    (ratio: number) => {
      const cur = this.controller.selectedEntry;
      if (cur && cur.id > 0 && typeof ratio === 'number' && Number.isFinite(ratio)) {
        this.controller.reportReadingProgress(cur.id, ratio);
      }
    }
  );

  aboutToAppear(): void {
    this.syncLoadingPillState();
    this.rebuildAndLoad();
  }

  aboutToDisappear(): void {
    this.clearLoadingTimer();
  }

  private clearLoadingTimer(): void {
    if (this.loadingTimerId >= 0) {
      clearTimeout(this.loadingTimerId);
      this.loadingTimerId = -1;
    }
  }

  @Monitor('controller.loadingEntryDetail')
  onLoadingDetailChanged(): void {
    this.syncLoadingPillState();
  }

  @Monitor('controller.pendingScrollSeq')
  onPendingScrollRequested(): void {
    this.consumePendingScrollIfReady();
  }

  private consumePendingScrollIfReady(): void {
    const ratio = this.controller.pendingScrollRatio;
    const curId = this.controller.selectedEntry?.id ?? 0;
    if (!this.webReady || ratio <= 0 || this.controller.readMode === 'embed' || curId <= 0 || this.lastLoadedEntryId !== curId) {
      return;
    }
    const clamped = Math.max(0, Math.min(1, ratio));
    this.controller.pendingScrollRatio = 0;
    setTimeout(() => {
      try {
        this.webController.runJavaScript(
          `(function(){var m=Math.max(0,document.documentElement.scrollHeight-window.innerHeight);if(m>0){window.scrollTo(0,Math.round(m*${clamped}));}})();`
        );
      } catch {
        // ignore runJavaScript failure during view transition
      }
    }, 120);
  }

  private syncLoadingPillState(): void {
    this.clearLoadingTimer();
    if (!this.controller.loadingEntryDetail) {
      this.showLoadingPill = false;
      return;
    }
    this.loadingTimerId = setTimeout(() => {
      this.loadingTimerId = -1;
      if (this.controller.loadingEntryDetail) {
        this.showLoadingPill = true;
      }
    }, 250);
  }

  @Monitor(
    'controller.selectedEntry',
    'controller.hydratingSelectedEntry',
    'controller.readMode',
    'controller.readerTheme',
    'controller.fontSize',
    'controller.lineHeight',
    'controller.readerWidthPx',
    'controller.annotationMarginNotes',
    'controller.entryAnnotations',
    'controller.feeds',
    'controller.isDarkMode'
  )
  onReaderStateChanged(): void {
    const curId = this.controller.selectedEntry?.id ?? 0;
    if (curId !== this.lastLoadedEntryId) {
      this.lastLoadedEntryId = curId;
      this.newQuoteText = '';
      this.newNoteText = '';
      this.activeCommentAnnId = 0;
      this.commentDraft = '';
      this.editingCommentAnnId = 0;
      this.editingCommentId = 0;
      this.editCommentDraft = '';
      this.selectedAnnotationId = 0;
    }
    this.rebuildAndLoad();
  }

  private headerHeight(): number {
    if (this.useNativeTitleBar && this.nativeHeaderHeightVp > 0) {
      return this.nativeHeaderHeightVp;
    }
    return this.controller.topAvoidVp + 56;
  }

  private buildReaderBottomTabsStyle(): HdsTabsFloatingStyle {
    return {
      barWidth: { smallWidth: 340, mediumWidth: 360, largeWidth: 360 },
      barSideMargin: 12,
      barBottomMargin: Math.max(8, this.controller.bottomAvoidVp),
      gradientMask: { maskColor: $r('app.color.page_background') },
      systemMaterialEffect: {
        materialType: hdsMaterial.MaterialType.IMMERSIVE,
        materialLevel: hdsMaterial.MaterialLevel.EXQUISITE
      },
      thermoCtrl: false
    };
  }

  private isEffectiveDark(): boolean {
    if (this.controller.readerTheme === 'dark') {
      return true;
    }
    if (this.controller.readerTheme === 'light' || this.controller.readerTheme === 'sepia') {
      return false;
    }
    return this.controller.isDarkMode;
  }

  private getThemeColors(theme: ReaderTheme): string[] {
    if (theme === 'dark' || (theme === 'auto' && this.controller.isDarkMode)) {
      return [
        'rgb(9,9,11)',
        'rgb(228,228,231)',
        'rgb(161,161,170)',
        'rgb(24,24,27)',
        'rgb(45,212,191)'
      ];
    }
    if (theme === 'sepia') {
      return [
        'rgb(251,245,233)',
        'rgb(63,50,35)',
        'rgb(120,101,80)',
        'rgb(243,233,212)',
        'rgb(15,118,110)'
      ];
    }
    return [
      'rgb(255,255,255)',
      'rgb(15,23,42)',
      'rgb(100,116,139)',
      'rgb(241,245,249)',
      'rgb(15,118,110)'
    ];
  }

  private escapeHtml(raw: string): string {
    return raw
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  private decodeBasicHtmlEntities(raw: string): string {
    return raw
      .replace(/&amp;/gi, '&')
      .replace(/&#38;|&#x26;/gi, '&')
      .replace(/&quot;/gi, '"')
      .replace(/&#39;|&apos;/gi, "'");
  }

  private proxyExternalMediaUrl(origUrl: string, articleUrl: string): string {
    const decodedUrl = this.decodeBasicHtmlEntities(origUrl);
    const refPart = articleUrl ? `&amp;ref=${encodeURIComponent(articleUrl)}` : '';
    return `https://feedweir.local/api/media/proxy?url=${encodeURIComponent(decodedUrl)}${refPart}`;
  }

  private splitSrcsetCandidates(raw: string): string[] {
    const parts: string[] = [];
    let start = 0;
    let seenSpaceInCand = false;
    for (let i = 0; i < raw.length; i += 1) {
      const ch = raw.charAt(i);
      if (/\s/.test(ch)) {
        if (raw.slice(start, i).trim()) {
          seenSpaceInCand = true;
        }
        continue;
      }
      if (ch !== ',') {
        continue;
      }
      const nextChar = raw.charAt(i + 1) || '';
      const rest = raw.slice(i + 1).trimStart();
      const looksLikeNewUrl = /^(?:https?:\/\/|\/\/|data:|javascript:)/i.test(rest);
      if (seenSpaceInCand || /\s/.test(nextChar) || looksLikeNewUrl) {
        const seg = raw.slice(start, i).trim();
        if (seg) {
          parts.push(seg);
        }
        start = i + 1;
        seenSpaceInCand = false;
      }
    }
    const tail = raw.slice(start).trim();
    if (tail) {
      parts.push(tail);
    }
    return parts;
  }

  private rewriteSrcsetAttr(srcsetVal: string, articleUrl: string): string {
    const candidates = this.splitSrcsetCandidates(srcsetVal);
    const out: string[] = [];
    for (let i = 0; i < candidates.length; i += 1) {
      const tokens = candidates[i].split(/\s+/);
      const rawUrl = (tokens[0] ?? '').trim();
      if (/^https?:\/\//i.test(rawUrl)) {
        tokens[0] = this.proxyExternalMediaUrl(rawUrl, articleUrl);
        out.push(tokens.join(' '));
      } else if (rawUrl.startsWith('/api/media/')) {
        tokens[0] = `https://feedweir.local${rawUrl}`;
        out.push(tokens.join(' '));
      } else if (/^(?:data:image\/|blob:)/i.test(rawUrl)) {
        // Keep data:image/* and blob: candidates already permitted by CSP img-src.
        out.push(tokens.join(' '));
      }
    }
    return out.join(', ');
  }

  private sanitizeAndRewriteHtml(rawHtml: string, articleUrl: string): string {
    if (!rawHtml) {
      return '';
    }
    let clean = rawHtml
      .replace(/<(script|iframe|object|embed|style|form|noscript|svg|math)\b[\s\S]*?<\/\1>/gi, '')
      .replace(/<(meta|base|link|input|button|textarea|select|iframe|object|embed|script)\b[^>]*\/?>/gi, '')
      .replace(/\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
      .replace(/\s+data-feed-id\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
      .replace(/(href|src|poster)\s*=\s*(["'])\s*(?:javascript|vbscript|data\s*:\s*text\/html):[\s\S]*?\2/gi, '$1=$2#$2');

    // Route external images, video posters, and <picture><source> candidates through virtual local proxy -> MediaCache + Bearer auth.
    // Scope <source> rewrites strictly inside <picture> so <video>/<audio> streams are never sent to image-only /api/media/proxy.
    // Match leading whitespace before src/poster/srcset so data-src/data-srcset are not accidentally rewritten.
    clean = clean.replace(
      /(<img\b[^>]*?\ssrc\s*=\s*)(["'])(https?:\/\/[^"']+)\2/gi,
      (_match: string, prefix: string, quote: string, origUrl: string) => {
        return `${prefix}${quote}${this.proxyExternalMediaUrl(origUrl, articleUrl)}${quote}`;
      }
    );
    clean = clean.replace(
      /(<video\b[^>]*?\sposter\s*=\s*)(["'])(https?:\/\/[^"']+)\2/gi,
      (_match: string, prefix: string, quote: string, origUrl: string) => {
        return `${prefix}${quote}${this.proxyExternalMediaUrl(origUrl, articleUrl)}${quote}`;
      }
    );
    clean = clean.replace(
      /(<img\b[^>]*?\ssrcset\s*=\s*)(["'])([^"']+)\2/gi,
      (_match: string, prefix: string, quote: string, srcsetVal: string) => {
        const rewritten = this.rewriteSrcsetAttr(srcsetVal, articleUrl);
        return rewritten ? `${prefix}${quote}${rewritten}${quote}` : `${prefix}${quote}${quote}`;
      }
    );
    clean = clean.replace(
      /<picture\b[^>]*>[\s\S]*?<\/picture>/gi,
      (pictureBlock: string) => {
        let next = pictureBlock.replace(
          /(<source\b[^>]*?\ssrc\s*=\s*)(["'])(https?:\/\/[^"']+)\2/gi,
          (_match: string, prefix: string, quote: string, origUrl: string) => {
            return `${prefix}${quote}${this.proxyExternalMediaUrl(origUrl, articleUrl)}${quote}`;
          }
        );
        next = next.replace(
          /(<source\b[^>]*?\ssrcset\s*=\s*)(["'])([^"']+)\2/gi,
          (_match: string, prefix: string, quote: string, srcsetVal: string) => {
            const rewritten = this.rewriteSrcsetAttr(srcsetVal, articleUrl);
            return rewritten ? `${prefix}${quote}${rewritten}${quote}` : `${prefix}${quote}${quote}`;
          }
        );
        return next;
      }
    );
    return clean;
  }

  private isAudioEnclosure(entry: Entry): boolean {
    if (!entry.enclosure_url) {
      return false;
    }
    const lowerType = (entry.enclosure_type ?? '').toLowerCase();
    const lowerUrl = entry.enclosure_url.toLowerCase();
    return (
      lowerType.startsWith('audio/') ||
      /\.(mp3|m4a|aac|ogg|opus|wav)(\?|$)/.test(lowerUrl)
    );
  }

  private isSafeHttpUrl(raw: string): boolean {
    const trimmed = raw.trim().toLowerCase();
    return trimmed.startsWith('http://') || trimmed.startsWith('https://');
  }

  private buildReaderDocument(entry: Entry): string {
    const palette = this.getThemeColors(this.controller.readerTheme);
    const bg = palette[0];
    const fg = palette[1];
    const muted = palette[2];
    const surface = palette[3];
    const accent = palette[4];
    const rawBody =
      this.controller.readMode === 'fulltext' && entry.has_fulltext && entry.fulltext_html
        ? entry.fulltext_html
        : entry.content_html || `<p>${this.escapeHtml(entry.summary || '（无正文内容）')}</p>`;
    const bodyHtml = this.sanitizeAndRewriteHtml(rawBody, entry.url);
    const nonce = `fw_${this.renderSeq}_${Date.now()}`;
    const topPad = Math.max(68, Math.round(this.controller.topAvoidVp + 66));
    const bottomPad = Math.max(96, Math.round(this.controller.bottomAvoidVp + 92));
    const maxWidthCss = this.controller.readerWidthPx === 0 ? '100%' : `${this.controller.readerWidthPx}px`;
    const marginNotesEnabled = this.controller.effectiveMarginNotesForEntry(entry);
    const activeViewMode = this.controller.readMode === 'fulltext' ? 'fulltext' : 'feed';

    const injectedAnns: InjectedAnnotationItem[] = [];
    for (let i = 0; i < this.controller.entryAnnotations.length; i++) {
      const a = this.controller.entryAnnotations[i];
      const cmts = a.comments ?? [];
      const latest = cmts.length > 0 ? cmts[cmts.length - 1].content : '';
      injectedAnns.push({
        id: a.id,
        view_mode: a.view_mode,
        quote_text: a.quote_text,
        color: a.color,
        note: a.note,
        comments_count: cmts.length,
        latest_comment: latest
      });
    }
    const safeAnnsJson = JSON.stringify(injectedAnns).replace(/</g, '\\u003c');

    const autoDarkCss =
      this.controller.readerTheme === 'auto'
        ? `@media (prefers-color-scheme: dark) {
             body { background: rgb(9,9,11); color: rgb(228,228,231); }
             .meta { color: rgb(161,161,170); border-color: rgb(39,39,42); }
             pre, code, blockquote { background: rgb(24,24,27); }
             a { color: rgb(45,212,191); }
           }`
        : '';

    return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0, maximum-scale=1.0" />
  <meta http-equiv="Content-Security-Policy" content="default-src 'self' https://feedweir.local; script-src 'nonce-${nonce}'; style-src 'unsafe-inline'; img-src 'self' https://feedweir.local data: blob:; media-src 'self' https://feedweir.local;" />
  <style>
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: ${topPad}px 20px ${bottomPad}px 20px;
      background: ${bg};
      color: ${fg};
      font-family: -apple-system, BlinkMacSystemFont, "HarmonyOS Sans", sans-serif;
      font-size: ${this.controller.fontSize}px;
      line-height: ${this.controller.lineHeight};
      word-break: break-word;
      -webkit-tap-highlight-color: transparent;
    }
    article { max-width: ${maxWidthCss}; margin: 0 auto; position: relative; }
    h1.fw-title { font-size: 1.44em; line-height: 1.34; font-weight: 700; margin: 0 0 12px 0; }
    .meta {
      font-size: 0.78em;
      color: ${muted};
      padding-bottom: 14px;
      margin-bottom: 20px;
      border-bottom: 1px solid rgba(128,128,128,0.22);
    }
    .fw-feed-link { color: ${accent}; font-weight: 600; cursor: pointer; }
    mark.fw-hl { padding: 1px 3px; border-radius: 4px; color: inherit; cursor: pointer; }
    mark.fw-hl-yellow { background: rgba(250,204,21,0.34); }
    mark.fw-hl-green { background: rgba(74,222,128,0.30); }
    mark.fw-hl-blue { background: rgba(96,165,250,0.30); }
    mark.fw-hl-pink { background: rgba(244,114,182,0.30); }
    .fw-margin-chip {
      display: inline-block;
      margin-left: 6px;
      padding: 2px 8px;
      border-radius: 8px;
      font-size: 0.78em;
      line-height: 1.4;
      background: ${surface};
      color: ${muted};
      border: 1px solid rgba(128,128,128,0.28);
      vertical-align: middle;
      cursor: pointer;
    }
    a { color: ${accent}; text-decoration: none; }
    img, video { max-width: 100%; height: auto; border-radius: 10px; margin: 10px 0; display: block; }
    pre {
      overflow-x: auto;
      padding: 13px;
      border-radius: 10px;
      background: ${surface};
      font-size: 0.85em;
      line-height: 1.55;
    }
    code { background: ${surface}; padding: 2px 5px; border-radius: 4px; }
    pre code { padding: 0; background: transparent; }
    blockquote {
      margin: 14px 0;
      padding: 10px 14px;
      border-left: 3px solid ${accent};
      background: ${surface};
      border-radius: 0 10px 10px 0;
    }
    table { width: 100%; border-collapse: collapse; margin: 14px 0; display: block; overflow-x: auto; }
    th, td { border: 1px solid rgba(128,128,128,0.25); padding: 6px 8px; text-align: left; }
    ${autoDarkCss}
  </style>
</head>
<body>
  <article>
    <h1 class="fw-title">${this.escapeHtml(entry.title || '(无标题)')}</h1>
    <div class="meta">
      <a href="#feed" class="fw-feed-link" data-feed-id="${entry.feed_id}">${this.escapeHtml(entry.feed_title || '')}</a>${entry.author ? ` · ${this.escapeHtml(entry.author)}` : ''}${entry.published_at ? ` · ${this.escapeHtml(entry.published_at.substring(0, 16).replace('T', ' '))}` : ''}
    </div>
    <div id="fw-content">${bodyHtml}</div>
  </article>
  <script nonce="${nonce}">
    (function() {
      var imgs = Array.prototype.slice.call(document.querySelectorAll('#fw-content img'));
      var items = [];
      imgs.forEach(function(img) {
        var u = img.getAttribute('src') || img.getAttribute('data-src') || '';
        if (u) {
          items.push({ img: img, url: u });
        }
      });
      var urls = items.map(function(item) { return item.url; });
      items.forEach(function(item, index) {
        item.img.addEventListener('click', function(ev) {
          ev.preventDefault();
          ev.stopPropagation();
          if (window.feedweirBridge && urls.length > 0) {
            window.feedweirBridge.openImage(index, JSON.stringify(urls));
          }
        });
      });

      var anns = ${safeAnnsJson};
      var marginEnabled = ${marginNotesEnabled ? 'true' : 'false'};
      var activeMode = '${activeViewMode}';
      var contentRoot = document.getElementById('fw-content');
      if (contentRoot && Array.isArray(anns)) {
        anns.forEach(function(ann) {
          if (!ann || !ann.quote_text) {
            return;
          }
          if (ann.view_mode && ann.view_mode !== activeMode) {
            return;
          }
          var walker = document.createTreeWalker(contentRoot, NodeFilter.SHOW_TEXT, {
            acceptNode: function(n) {
              var pe = n.parentElement;
              if (pe && pe.closest && pe.closest('mark.fw-hl, .fw-margin-chip')) {
                return NodeFilter.FILTER_REJECT;
              }
              return NodeFilter.FILTER_ACCEPT;
            }
          });
          var node;
          while ((node = walker.nextNode())) {
            var txt = node.nodeValue || '';
            var idx = txt.indexOf(ann.quote_text);
            if (idx >= 0 && node.parentNode) {
              var before = document.createTextNode(txt.slice(0, idx));
              var mark = document.createElement('mark');
              mark.className = 'fw-hl fw-hl-' + (ann.color || 'yellow');
              mark.setAttribute('data-ann-id', String(ann.id));
              mark.textContent = ann.quote_text;
              mark.addEventListener('click', function(ev) {
                ev.preventDefault();
                ev.stopPropagation();
                if (window.feedweirBridge && window.feedweirBridge.selectAnnotation) {
                  window.feedweirBridge.selectAnnotation(ann.id);
                }
              });
              var after = document.createTextNode(txt.slice(idx + ann.quote_text.length));
              var parent = node.parentNode;
              parent.insertBefore(before, node);
              parent.insertBefore(mark, node);
              if (marginEnabled && (ann.note || ann.comments_count > 0)) {
                var chip = document.createElement('span');
                chip.className = 'fw-margin-chip';
                var summaryText = ann.note || ann.latest_comment || '';
                if (summaryText.length > 36) {
                  summaryText = summaryText.slice(0, 36) + '…';
                }
                if (ann.comments_count > 0) {
                  summaryText = summaryText + (summaryText ? ' · ' : '') + String(ann.comments_count) + '条评论';
                }
                chip.textContent = summaryText;
                chip.addEventListener('click', function(ev) {
                  ev.preventDefault();
                  ev.stopPropagation();
                  if (window.feedweirBridge && window.feedweirBridge.selectAnnotation) {
                    window.feedweirBridge.selectAnnotation(ann.id);
                  }
                });
                parent.insertBefore(chip, node);
              }
              parent.insertBefore(after, node);
              parent.removeChild(node);
              break;
            }
          }
        });
      }

      document.addEventListener('click', function(ev) {
        var el = ev.target;
        while (el && el.tagName !== 'A' && el.tagName !== 'IMG') {
          el = el.parentElement;
        }
        if (el && el.tagName === 'A' && el.getAttribute) {
          var feedIdAttr = el.getAttribute('data-feed-id');
          if (feedIdAttr && window.feedweirBridge && window.feedweirBridge.openFeed) {
            ev.preventDefault();
            window.feedweirBridge.openFeed(parseInt(feedIdAttr, 10) || 0);
            return;
          }
          var href = el.getAttribute('href') || '';
          if (href && /^https?:\\/\\//i.test(href) && window.feedweirBridge) {
            ev.preventDefault();
            window.feedweirBridge.openExternal(href);
          }
        }
      });

      var fwScrollTimer = null;
      window.addEventListener('scroll', function() {
        if (fwScrollTimer) {
          clearTimeout(fwScrollTimer);
        }
        fwScrollTimer = setTimeout(function() {
          var max = Math.max(0, document.documentElement.scrollHeight - window.innerHeight);
          if (max > 0 && window.feedweirBridge && window.feedweirBridge.reportScroll) {
            window.feedweirBridge.reportScroll(Math.min(1, Math.max(0, window.scrollY / max)));
          }
        }, 300);
      }, { passive: true });
    })();
  </script>
</body>
</html>`;
  }

  private annotationsStamp(): string {
    const anns = this.controller.entryAnnotations;
    let out = `${anns.length}`;
    for (let i = 0; i < anns.length; i++) {
      const a = anns[i];
      out += `_${a.id}:${a.color}:${a.updated_at}:${a.comments?.length ?? 0}`;
    }
    return out;
  }

  private rebuildAndLoad(force: boolean = false): void {
    const entry = this.controller.selectedEntry;
    if (!entry) {
      this.lastRenderedKey = '';
      return;
    }
    if (this.controller.hydratingSelectedEntry && this.controller.readMode !== 'embed') {
      return;
    }
    const marginOn = this.controller.effectiveMarginNotesForEntry(entry);
    const renderKey =
      `${entry.id}|${this.controller.readMode}|${this.controller.readerTheme}|` +
      `${this.controller.isDarkMode}|${this.controller.fontSize}|${this.controller.lineHeight}|` +
      `${this.controller.readerWidthPx}|${marginOn ? 1 : 0}|${this.annotationsStamp()}|` +
      `${entry.content_html.length}|${entry.fulltext_html.length}|${entry.has_fulltext}`;
    if (!force && renderKey === this.lastRenderedKey) {
      return;
    }

    this.renderSeq += 1;
    if (this.controller.readMode === 'embed' && this.isSafeHttpUrl(entry.url)) {
      if (this.embedReady) {
        try {
          this.embedWebController.loadUrl(entry.url);
          this.lastRenderedKey = renderKey;
        } catch {
          // ignore loadUrl while webview is tearing down
        }
      }
      return;
    }
    this.renderedHtml = this.buildReaderDocument(entry);
    if (this.webReady) {
      try {
        this.webController.loadUrl(`${READER_VIRTUAL_URL}?v=${this.renderSeq}`);
        this.lastRenderedKey = renderKey;
      } catch {
        // ignore loadUrl while webview is tearing down
      }
    }
  }

  private switchReadMode(mode: ReadMode): void {
    const cur = this.controller.selectedEntry;
    if (mode === 'fulltext' && cur && !(cur.has_fulltext && cur.fulltext_html)) {
      void this.controller.fetchFulltextForSelected(false);
      return;
    }
    this.controller.readMode = mode;
  }

  private readModeSymbol(): Resource {
    if (this.controller.readMode === 'fulltext') {
      return $r('sys.symbol.book');
    }
    if (this.controller.readMode === 'embed') {
      return $r('sys.symbol.compass');
    }
    return $r('sys.symbol.doc_text');
  }

  private readModeLabel(): string {
    if (this.controller.readMode === 'fulltext') {
      return '全文';
    }
    if (this.controller.readMode === 'embed') {
      return '原网页';
    }
    return '源文';
  }

  private handleInterceptRequest(url: string): WebResourceResponse | null {
    if (url.startsWith(READER_VIRTUAL_URL)) {
      const resp = new WebResourceResponse();
      resp.setResponseData(this.renderedHtml);
      resp.setResponseEncoding('utf-8');
      resp.setResponseMimeType('text/html');
      resp.setResponseCode(200);
      resp.setReasonMessage('OK');
      resp.setResponseIsReady(true);
      return resp;
    }
    const mediaPrefix = 'https://feedweir.local/api/media/';
    if (url.startsWith(mediaPrefix)) {
      const relPath = url.substring('https://feedweir.local'.length);
      const resp = new WebResourceResponse();
      resp.setResponseIsReady(false);
      void this.controller.fetchCachedMedia(relPath)
        .then((cached) => {
          if (cached) {
            resp.setResponseData(cached.data);
            resp.setResponseMimeType(cached.mimeType);
            resp.setResponseCode(200);
            resp.setReasonMessage('OK');
          } else {
            resp.setResponseData('');
            resp.setResponseMimeType('text/plain');
            resp.setResponseCode(404);
            resp.setReasonMessage('Not Found');
          }
          resp.setResponseIsReady(true);
        })
        .catch(() => {
          resp.setResponseData('');
          resp.setResponseMimeType('text/plain');
          resp.setResponseCode(502);
          resp.setReasonMessage('Error');
          resp.setResponseIsReady(true);
        });
      return resp;
    }
    return null;
  }

  @Builder
  private moreMenuBuilder() {
    Menu() {
      if (this.controller.selectedEntry) {
        MenuItem({ content: this.controller.selectedEntry.is_read ? '标为未读' : '标为已读' })
          .onClick(() => {
            if (this.controller.selectedEntry) {
              void this.controller.toggleEntryRead(this.controller.selectedEntry);
            }
          })

        MenuItem({ content: '重新提取网页全文' })
          .onClick(() => {
            void this.controller.fetchFulltextForSelected(true);
          })

        MenuItem({
          content: this.controller.selectedEntry.is_media_pinned ? '取消永久离线归档' : '永久离线归档'
        })
          .onClick(() => {
            if (this.controller.selectedEntry) {
              void this.controller.toggleEntryMediaPin(this.controller.selectedEntry);
            }
          })

        MenuItem({ content: '定位所属订阅源' })
          .onClick(() => {
            if (this.controller.selectedEntry) {
              this.onJumpToFeed(this.controller.selectedEntry.feed_id);
            }
          })

        MenuItem({ content: this.controller.ttsController.isSpeaking ? '停止语音朗读' : '语音朗读正文' })
          .onClick(() => {
            const cur = this.controller.selectedEntry;
            if (cur) {
              const text = `${cur.title}。${cur.fulltext_html || cur.content_html || cur.summary}`;
              void this.controller.ttsController.speak(cur.id, text).catch((err: Error) => {
                this.controller.showToast(err.message || '语音朗读初始化失败');
              });
            }
          })

        if (this.isAudioEnclosure(this.controller.selectedEntry)) {
          MenuItem({ content: '收听播客音频' })
            .onClick(() => {
              if (this.controller.selectedEntry) {
                void this.controller.playPodcastForEntry(this.controller.selectedEntry);
                this.onOpenPodcastSheet();
              }
            })
        }

        if (this.controller.capabilities.markdown_export) {
          MenuItem({ content: '复制文章 Markdown' })
            .onClick(() => {
              if (this.controller.selectedEntry) {
                void this.controller.copyEntryMarkdown(this.controller.selectedEntry.id, 'full');
              }
            })

          MenuItem({ content: '复制划线笔记 Markdown' })
            .onClick(() => {
              if (this.controller.selectedEntry) {
                void this.controller.copyEntryMarkdown(this.controller.selectedEntry.id, 'highlights');
              }
            })

          MenuItem({ content: '系统分享 Markdown' })
            .onClick(() => {
              if (this.controller.selectedEntry) {
                void this.controller.shareEntryMarkdown(this.controller.selectedEntry.id, 'full');
              }
            })
        }

        if (this.controller.selectedEntry.url) {
          MenuItem({ content: '复制分享/接续链接' })
            .onClick(() => {
              void this.controller.copyShareLinkForCurrentEntry();
            })

          MenuItem({ content: '系统浏览器打开原文' })
            .onClick(() => {
              if (this.controller.selectedEntry) {
                this.controller.openExternalUrl(this.controller.selectedEntry.url);
              }
            })
        }
      }
    }
  }

  @Builder
  private headerTrailingBuilder() {
    CircleIconButton({
      symbol: $r('sys.symbol.dot_grid_1x2'),
      iconSize: IconButtonMetrics.GLYPH_SIZE,
      bgColor: $r('app.color.surface_subtle'),
      iconColor: $r('app.color.text_main'),
      label: '更多操作',
      hasMenu: true,
      menuBuilder: (): void => {
        this.moreMenuBuilder();
      }
    })
  }

  @Builder
  private readerBottomBarBuilder() {
    Row() {
      if (this.controller.selectedEntry) {
        CircleIconButton({
          symbol: $r('sys.symbol.chevron_left'),
          iconSize: 28,
          btnSize: 44,
          bgColor: Color.Transparent,
          iconColor: $r('sys.color.icon_primary'),
          enabledBtn: this.controller.canOpenAdjacentEntry(-1),
          label: '上一篇',
          onTap: () => {
            void this.controller.openAdjacentEntry(-1);
          }
        })

        CircleIconButton({
          symbol: $r('sys.symbol.chevron_right'),
          iconSize: 28,
          btnSize: 44,
          bgColor: Color.Transparent,
          iconColor: $r('sys.color.icon_primary'),
          enabledBtn: this.controller.canOpenAdjacentEntry(1),
          label: '下一篇',
          onTap: () => {
            void this.controller.openAdjacentEntry(1);
          }
        })

        CircleIconButton({
          symbol: this.readModeSymbol(),
          iconSize: 25,
          btnSize: 44,
          bgColor:
            this.controller.readMode === 'feed'
              ? Color.Transparent
              : $r('app.color.accent_soft_bg'),
          iconColor:
            this.controller.readMode === 'feed'
              ? $r('sys.color.icon_primary')
              : $r('app.color.accent_soft_text'),
          label: '切换阅读模式',
          onTap: () => {
            const order: ReadMode[] = ['feed', 'fulltext', 'embed'];
            const idx = order.indexOf(this.controller.readMode);
            this.switchReadMode(order[(idx + 1) % order.length]);
          }
        })

        CircleIconButton({
          symbol: this.controller.selectedEntry.is_read_later
            ? $r('sys.symbol.bookmark_fill')
            : $r('sys.symbol.bookmark'),
          iconSize: 25,
          btnSize: 44,
          bgColor: this.controller.selectedEntry.is_read_later
            ? $r('app.color.warning_soft_bg')
            : Color.Transparent,
          iconColor: this.controller.selectedEntry.is_read_later
            ? $r('app.color.warning_text')
            : $r('sys.color.icon_primary'),
          label: '稍后阅读',
          onTap: () => {
            if (this.controller.selectedEntry) {
              void this.controller.toggleEntryReadLater(this.controller.selectedEntry);
            }
          }
        })

        CircleIconButton({
          symbol: this.isAudioEnclosure(this.controller.selectedEntry)
            ? $r('sys.symbol.headphones')
            : $r('sys.symbol.speaker_wave_2'),
          iconSize: 25,
          btnSize: 44,
          bgColor:
            this.controller.ttsController.isSpeaking ||
            this.controller.podcastPlayer.activeTrack?.entryId === this.controller.selectedEntry.id
              ? $r('app.color.accent_soft_bg')
              : Color.Transparent,
          iconColor:
            this.controller.ttsController.isSpeaking ||
            this.controller.podcastPlayer.activeTrack?.entryId === this.controller.selectedEntry.id
              ? $r('app.color.accent_soft_text')
              : $r('sys.color.icon_primary'),
          label: this.isAudioEnclosure(this.controller.selectedEntry) ? '收听播客' : '语音朗读',
          onTap: () => {
            const cur = this.controller.selectedEntry;
            if (!cur) {
              return;
            }
            if (this.isAudioEnclosure(cur)) {
              void this.controller.playPodcastForEntry(cur);
              this.onOpenPodcastSheet();
            } else if (this.controller.ttsController.isSpeaking) {
              this.controller.ttsController.stop();
            } else {
              const text = `${cur.title}。${cur.fulltext_html || cur.content_html || cur.summary}`;
              void this.controller.ttsController.speak(cur.id, text).catch((err: Error) => {
                this.controller.showToast(err.message || '语音朗读初始化失败');
              });
            }
          }
        })

        CircleIconButton({
          symbol: $r('sys.symbol.doc_plaintext'),
          iconSize: 23,
          btnSize: 44,
          bgColor:
            this.notesSheetOpen ||
            (this.controller.breakpoint === 'lg' && this.controller.notesPanelPinned) ||
            this.controller.entryAnnotations.length > 0
              ? $r('app.color.accent_soft_bg')
              : Color.Transparent,
          iconColor:
            this.notesSheetOpen ||
            (this.controller.breakpoint === 'lg' && this.controller.notesPanelPinned) ||
            this.controller.entryAnnotations.length > 0
              ? $r('app.color.accent_soft_text')
              : $r('sys.color.icon_primary'),
          label: '划线与笔记',
          onTap: () => {
            if (this.controller.breakpoint === 'lg') {
              this.controller.setNotesPanelPinned(!this.controller.notesPanelPinned);
            } else {
              this.notesSheetOpen = true;
            }
          }
        })

        CircleIconButton({
          symbol: $r('sys.symbol.character'),
          iconSize: 24,
          btnSize: 44,
          bgColor: this.typoSheetOpen ? $r('app.color.accent_soft_bg') : Color.Transparent,
          iconColor: this.typoSheetOpen ? $r('app.color.accent_soft_text') : $r('sys.color.icon_primary'),
          label: '阅读排版设置',
          onTap: () => {
            this.typoSheetOpen = true;
          }
        })
      }
    }
    .width('100%')
    .height(56)
    .padding({ left: 8, right: 8 })
    .justifyContent(FlexAlign.SpaceEvenly)
    .alignItems(VerticalAlign.Center)
  }

  @Builder
  private themeCardBuilder(theme: ReaderTheme, label: string, bgColor: ResourceColor, fgColor: ResourceColor) {
    Column({ space: 6 }) {
      Text('Aa')
        .fontSize(17)
        .fontWeight(FontWeight.Bold)
        .fontColor(fgColor)
      Text(label)
        .fontSize(11)
        .fontColor(fgColor)
    }
    .layoutWeight(1)
    .height(64)
    .justifyContent(FlexAlign.Center)
    .borderRadius(12)
    .backgroundColor(bgColor)
    .border({
      width: this.controller.readerTheme === theme ? 2 : 0.8,
      color: this.controller.readerTheme === theme ? $r('app.color.accent_primary') : $r('app.color.card_border')
    })
    .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.97 })
    .onClick(() => {
      this.controller.setReaderTypography(theme);
    })
  }

  @Builder
  private typographySheetBuilder() {
    Scroll() {
      Column({ space: 18 }) {
        PageHeader({
          title: '阅读排版与主题',
          subtitle: `当前模式：${this.readModeLabel()}`,
          titleSize: 18
        })

        // Content mode selector
        Row({ space: 8 }) {
          ForEach(['feed', 'fulltext', 'embed'] as ReadMode[], (m: ReadMode) => {
            Button(m === 'feed' ? '订阅源正文' : m === 'fulltext' ? '网页全文' : '内嵌原网页', {
              type: ButtonType.Normal
            })
              .layoutWeight(1)
              .height(40)
              .fontSize(12)
              .borderRadius(10)
              .backgroundColor(
                this.controller.readMode === m ? $r('app.color.accent_primary') : $r('app.color.surface_subtle')
              )
              .fontColor(
                this.controller.readMode === m ? $r('app.color.on_accent_text') : $r('app.color.text_secondary')
              )
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.switchReadMode(m);
              })
          }, (m: ReadMode) => m)
        }
        .width('100%')

        // Theme preview cards
        Row({ space: 10 }) {
          this.themeCardBuilder(
            'auto',
            '跟随系统',
            this.controller.isDarkMode ? $r('app.color.preview_dark_bg') : $r('app.color.preview_light_bg'),
            this.controller.isDarkMode ? $r('app.color.preview_dark_fg') : $r('app.color.preview_light_fg')
          )
          this.themeCardBuilder('light', '纯白', $r('app.color.preview_light_bg'), $r('app.color.preview_light_fg'))
          this.themeCardBuilder('sepia', '羊皮纸', $r('app.color.preview_sepia_bg'), $r('app.color.preview_sepia_fg'))
          this.themeCardBuilder('dark', '夜间', $r('app.color.preview_dark_bg'), $r('app.color.preview_dark_fg'))
        }
        .width('100%')

        // Font size
        Row({ space: 10 }) {
          Text('字号')
            .fontSize(13)
            .fontColor($r('app.color.text_secondary'))
            .width(42)
          CircleIconButton({
            symbol: $r('sys.symbol.chevron_left'),
            iconSize: 16,
            btnSize: 40,
            bgColor: $r('app.color.surface_subtle'),
            label: '减小字号',
            onTap: () => {
              this.controller.setReaderTypography(undefined, this.controller.fontSize - 1, undefined);
            }
          })
          Slider({ value: this.controller.fontSize, min: 14, max: 24, step: 1 })
            .layoutWeight(1)
            .trackColor($r('app.color.surface_subtle'))
            .selectedColor($r('app.color.accent_primary'))
            .blockColor($r('app.color.accent_primary'))
            .onChange((val: number) => {
              this.controller.setReaderTypography(undefined, val, undefined);
            })
          Text(`${this.controller.fontSize}`)
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_main'))
            .width(28)
            .textAlign(TextAlign.End)
        }
        .width('100%')

        // Line height
        Row({ space: 10 }) {
          Text('行距')
            .fontSize(13)
            .fontColor($r('app.color.text_secondary'))
            .width(42)
          Slider({ value: this.controller.lineHeight * 100, min: 130, max: 240, step: 5 })
            .layoutWeight(1)
            .trackColor($r('app.color.surface_subtle'))
            .selectedColor($r('app.color.accent_primary'))
            .blockColor($r('app.color.accent_primary'))
            .onChange((val: number) => {
              this.controller.setReaderTypography(undefined, undefined, val / 100);
            })
          Text(this.controller.lineHeight.toFixed(2))
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_main'))
            .width(38)
            .textAlign(TextAlign.End)
        }
        .width('100%')

        // Reader content width presets (#9)
        Row({ space: 8 }) {
          Text('宽度')
            .fontSize(13)
            .fontColor($r('app.color.text_secondary'))
            .width(42)
          ForEach([640, 720, 860, 0], (w: number) => {
            Button(w === 0 ? '自适应' : `${w}`, { type: ButtonType.Normal })
              .layoutWeight(1)
              .height(40)
              .fontSize(12)
              .borderRadius(10)
              .backgroundColor(
                this.controller.readerWidthPx === w ? $r('app.color.accent_primary') : $r('app.color.surface_subtle')
              )
              .fontColor(
                this.controller.readerWidthPx === w ? $r('app.color.on_accent_text') : $r('app.color.text_secondary')
              )
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.controller.setReaderWidthPx(w);
              })
          }, (w: number) => `reader_w_${w}`)
        }
        .width('100%')

        // Margin notes toggle (#2)
        Row() {
          Text('文中显示侧边备注')
            .fontSize(13)
            .fontColor($r('app.color.text_main'))
            .layoutWeight(1)
          Toggle({ type: ToggleType.Switch, isOn: this.controller.annotationMarginNotes })
            .selectedColor($r('app.color.accent_primary'))
            .switchPointColor($r('app.color.on_accent_text'))
            .switchStyle({ unselectedColor: $r('app.color.input_border') })
            .accessibilityText('切换文中侧边备注显示')
            .onChange((isOn: boolean) => {
              this.controller.setAnnotationMarginNotes(isOn);
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
    }
    .width('100%')
    .constraintSize({ maxHeight: 480 })
    .scrollBar(BarState.Off)
  }

  private annotationBarColor(color: AnnotationColor): Resource {
    if (color === 'green') {
      return $r('app.color.hl_green_bar');
    }
    if (color === 'blue') {
      return $r('app.color.hl_blue_bar');
    }
    if (color === 'pink') {
      return $r('app.color.hl_pink_bar');
    }
    return $r('app.color.hl_yellow_bar');
  }

  private formatAnnotationTime(iso: string): string {
    if (!iso) {
      return '';
    }
    return iso.substring(0, 16).replace('T', ' ');
  }

  private async submitNewAnnotation(): Promise<void> {
    const entry = this.controller.selectedEntry;
    if (!entry) {
      return;
    }
    const cleanQuote = this.newQuoteText.trim();
    const cleanNote = this.newNoteText.trim();
    if (!cleanQuote && !cleanNote) {
      this.controller.showToast('请输入摘录原文或笔记内容');
      return;
    }
    this.savingNote = true;
    try {
      const quoteFallback = (entry.title || '正文摘录').substring(0, 80);
      const created = await this.controller.createAnnotation(entry.id, {
        view_mode: this.controller.readMode === 'fulltext' ? 'fulltext' : 'feed',
        quote_text: cleanQuote || quoteFallback,
        prefix_context: '',
        suffix_context: '',
        color: this.newColor,
        note: cleanNote
      });
      if (created) {
        this.newQuoteText = '';
        this.newNoteText = '';
      }
    } finally {
      this.savingNote = false;
    }
  }

  private async submitAnnotationComment(annotationId: number): Promise<void> {
    const clean = this.commentDraft.trim();
    if (!clean) {
      this.controller.showToast('请输入评论内容');
      return;
    }
    this.savingComment = true;
    try {
      const updated = await this.controller.addAnnotationComment(annotationId, clean);
      if (updated) {
        this.commentDraft = '';
        this.activeCommentAnnId = 0;
      }
    } finally {
      this.savingComment = false;
    }
  }

  private async submitEditAnnotationComment(annotationId: number, commentId: number): Promise<void> {
    const clean = this.editCommentDraft.trim();
    if (!clean) {
      this.controller.showToast('请输入评论内容');
      return;
    }
    this.savingComment = true;
    try {
      const updated = await this.controller.updateAnnotationComment(annotationId, commentId, clean);
      if (updated) {
        this.editingCommentAnnId = 0;
        this.editingCommentId = 0;
        this.editCommentDraft = '';
      }
    } finally {
      this.savingComment = false;
    }
  }

  @Builder
  private notesPanelContentBuilder(inSheet: boolean) {
    Column({ space: 12 }) {
      Row({ space: 8 }) {
        Column({ space: 2 }) {
          Text(`划线与笔记 (${this.controller.entryAnnotations.length})`)
            .fontSize(16)
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_main'))
          if (this.controller.selectedEntry) {
            Text(this.controller.selectedEntry.title)
              .fontSize(11)
              .fontColor($r('app.color.text_muted'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (!inSheet) {
          CircleIconButton({
            symbol: $r('sys.symbol.xmark'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            label: '收起固定笔记栏',
            onTap: () => {
              this.controller.setNotesPanelPinned(false);
            }
          })
        }
      }
      .width('100%')

      // Quick create highlight/note form
      Column({ space: 8 }) {
        TextInput({ placeholder: '摘录原文片段（可选）', text: this.newQuoteText })
          .width('100%')
          .height(40)
          .fontSize(13)
          .fontColor($r('app.color.text_main'))
          .placeholderColor($r('app.color.text_muted'))
          .caretColor($r('app.color.accent_border'))
          .selectedBackgroundColor($r('app.color.accent_soft_bg'))
          .backgroundColor($r('app.color.input_background'))
          .borderRadius(10)
          .border({ width: 1, color: $r('app.color.input_border') })
          .stateStyles({
            focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
            normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
          })
          .onChange((v: string) => {
            this.newQuoteText = v;
          })

        TextInput({ placeholder: '添加笔记或想法...', text: this.newNoteText })
          .width('100%')
          .height(40)
          .fontSize(13)
          .fontColor($r('app.color.text_main'))
          .placeholderColor($r('app.color.text_muted'))
          .caretColor($r('app.color.accent_border'))
          .selectedBackgroundColor($r('app.color.accent_soft_bg'))
          .backgroundColor($r('app.color.input_background'))
          .borderRadius(10)
          .border({ width: 1, color: $r('app.color.input_border') })
          .stateStyles({
            focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
            normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
          })
          .onChange((v: string) => {
            this.newNoteText = v;
          })

        Row({ space: 8 }) {
          ForEach(['yellow', 'green', 'blue', 'pink'] as AnnotationColor[], (c: AnnotationColor) => {
            Button({ type: ButtonType.Circle }) {
              Stack({ alignContent: Alignment.Center }) {
                Column()
                  .width(22)
                  .height(22)
                  .borderRadius(11)
                  .backgroundColor(this.annotationBarColor(c))
                  .border(
                    this.newColor === c
                      ? { width: 2, color: $r('app.color.text_main') }
                      : { width: 0 }
                  )
              }
              .width(40)
              .height(40)
            }
            .width(40)
            .height(40)
            .backgroundColor(Color.Transparent)
            .accessibilityText(`选择高亮颜色 ${c}`)
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.newColor = c;
            })
          }, (c: AnnotationColor) => `hl_color_${c}`)

          Blank()

          Button(this.savingNote ? '保存中...' : '保存笔记')
            .type(ButtonType.Normal)
            .height(40)
            .padding({ left: 14, right: 14 })
            .fontSize(13)
            .borderRadius(10)
            .backgroundColor($r('app.color.accent_primary'))
            .fontColor($r('app.color.on_accent_text'))
            .enabled(!this.savingNote && (this.newQuoteText.trim().length > 0 || this.newNoteText.trim().length > 0))
            .stateStyles({
              pressed: { .opacity(0.75) },
              disabled: { .opacity(0.45) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.submitNewAnnotation();
            })
        }
        .width('100%')
      }
      .width('100%')
      .padding(12)
      .borderRadius(12)
      .backgroundColor($r('app.color.surface_background'))
      .border({ width: 0.5, color: $r('app.color.card_border') })

      Scroll() {
        Column({ space: 10 }) {
          if (this.controller.entryAnnotations.length === 0) {
            Column({ space: 6 }) {
              Text(this.controller.loadingAnnotations ? '正在同步笔记...' : '暂无划线与笔记')
                .fontSize(13)
                .fontColor($r('app.color.text_muted'))
              Text('支持跨设备同步划线颜色、笔记与多条追评历史')
                .fontSize(11)
                .fontColor($r('app.color.text_subtle'))
            }
            .width('100%')
            .padding({ top: 24, bottom: 24 })
            .alignItems(HorizontalAlign.Center)
          } else {
            ForEach(this.controller.entryAnnotations, (ann: EntryAnnotation) => {
              Column({ space: 8 }) {
                Row({ space: 8 }) {
                  Column()
                    .width(3)
                    .height(28)
                    .borderRadius(2)
                    .backgroundColor(this.annotationBarColor(ann.color))

                  Text(ann.quote_text)
                    .fontSize(12)
                    .fontColor($r('app.color.text_secondary'))
                    .layoutWeight(1)
                    .maxLines(3)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })

                  CircleIconButton({
                    symbol: $r('sys.symbol.trash'),
                    iconSize: 16,
                    btnSize: 40,
                    bgColor: Color.Transparent,
                    iconColor: $r('app.color.danger_text'),
                    label: '删除笔记',
                    onTap: () => {
                      void this.controller.deleteAnnotation(ann.id);
                    }
                  })
                }
                .width('100%')
                .alignItems(VerticalAlign.Top)

                if (ann.note) {
                  Text(ann.note)
                    .fontSize(13)
                    .fontWeight(FontWeight.Medium)
                    .fontColor($r('app.color.text_main'))
                    .width('100%')
                }

                // Chronological comments timeline (#3)
                if (ann.comments && ann.comments.length > 0) {
                  Column({ space: 6 }) {
                    ForEach(ann.comments, (cmt: AnnotationComment) => {
                      if (this.editingCommentId === cmt.id && this.editingCommentAnnId === ann.id) {
                        Row({ space: 6 }) {
                          TextInput({ placeholder: '编辑评论...', text: this.editCommentDraft })
                            .layoutWeight(1)
                            .height(40)
                            .fontSize(12)
                            .fontColor($r('app.color.text_main'))
                            .placeholderColor($r('app.color.text_muted'))
                            .caretColor($r('app.color.accent_border'))
                            .selectedBackgroundColor($r('app.color.accent_soft_bg'))
                            .backgroundColor($r('app.color.input_background'))
                            .borderRadius(10)
                            .border({ width: 1, color: $r('app.color.input_border') })
                            .stateStyles({
                              focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                              normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
                            })
                            .onChange((val: string) => {
                              this.editCommentDraft = val;
                            })

                          CircleIconButton({
                            symbol: $r('sys.symbol.checkmark'),
                            iconSize: 16,
                            btnSize: 40,
                            bgColor: $r('app.color.accent_primary'),
                            iconColor: $r('app.color.on_accent_text'),
                            enabledBtn: !this.savingComment && this.editCommentDraft.trim().length > 0,
                            label: '保存修改评论',
                            onTap: () => {
                              void this.submitEditAnnotationComment(ann.id, cmt.id);
                            }
                          })

                          CircleIconButton({
                            symbol: $r('sys.symbol.xmark'),
                            iconSize: 14,
                            btnSize: 40,
                            bgColor: Color.Transparent,
                            iconColor: $r('app.color.text_subtle'),
                            label: '取消编辑',
                            onTap: () => {
                              this.editingCommentAnnId = 0;
                              this.editingCommentId = 0;
                              this.editCommentDraft = '';
                            }
                          })
                        }
                        .width('100%')
                      } else {
                        Row({ space: 4 }) {
                          Column({ space: 2 }) {
                            Text(cmt.content)
                              .fontSize(12)
                              .fontColor($r('app.color.text_main'))
                            Text(this.formatAnnotationTime(cmt.created_at))
                              .fontSize(10)
                              .fontColor($r('app.color.text_subtle'))
                          }
                          .layoutWeight(1)
                          .alignItems(HorizontalAlign.Start)

                          CircleIconButton({
                            symbol: $r('sys.symbol.square_and_pencil'),
                            iconSize: 14,
                            btnSize: 40,
                            bgColor: Color.Transparent,
                            iconColor: $r('app.color.text_subtle'),
                            label: '编辑评论',
                            onTap: () => {
                              this.editingCommentAnnId = ann.id;
                              this.editingCommentId = cmt.id;
                              this.editCommentDraft = cmt.content;
                            }
                          })

                          CircleIconButton({
                            symbol: $r('sys.symbol.xmark'),
                            iconSize: 14,
                            btnSize: 40,
                            bgColor: Color.Transparent,
                            iconColor: $r('app.color.text_subtle'),
                            label: '删除评论',
                            onTap: () => {
                              void this.controller.deleteAnnotationComment(ann.id, cmt.id);
                            }
                          })
                        }
                        .width('100%')
                        .padding({ left: 8, right: 2, top: 4, bottom: 4 })
                        .borderRadius(8)
                        .backgroundColor($r('app.color.surface_subtle'))
                      }
                    }, (cmt: AnnotationComment) => `cmt_${cmt.id}_${cmt.updated_at}`)
                  }
                  .width('100%')
                }

                if (this.activeCommentAnnId === ann.id) {
                  Row({ space: 6 }) {
                    TextInput({ placeholder: '输入追加评论...', text: this.commentDraft })
                      .layoutWeight(1)
                      .height(40)
                      .fontSize(12)
                      .fontColor($r('app.color.text_main'))
                      .placeholderColor($r('app.color.text_muted'))
                      .caretColor($r('app.color.accent_border'))
                      .selectedBackgroundColor($r('app.color.accent_soft_bg'))
                      .backgroundColor($r('app.color.input_background'))
                      .borderRadius(10)
                      .border({ width: 1, color: $r('app.color.input_border') })
                      .stateStyles({
                        focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                        normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
                      })
                      .onChange((val: string) => {
                        this.commentDraft = val;
                      })

                    CircleIconButton({
                      symbol: $r('sys.symbol.paperplane_fill'),
                      iconSize: 17,
                      btnSize: 40,
                      bgColor: $r('app.color.accent_primary'),
                      iconColor: $r('app.color.on_accent_text'),
                      enabledBtn: !this.savingComment && this.commentDraft.trim().length > 0,
                      label: '发送评论',
                      onTap: () => {
                        void this.submitAnnotationComment(ann.id);
                      }
                    })
                  }
                  .width('100%')
                } else {
                  Row() {
                    Text(this.formatAnnotationTime(ann.updated_at || ann.created_at))
                      .fontSize(10)
                      .fontColor($r('app.color.text_subtle'))
                    Blank()
                    Button('追加评论')
                      .type(ButtonType.Normal)
                      .height(40)
                      .padding({ left: 10, right: 10 })
                      .fontSize(11)
                      .borderRadius(8)
                      .backgroundColor($r('app.color.surface_subtle'))
                      .fontColor($r('app.color.accent_soft_text'))
                      .stateStyles({
                        pressed: { .opacity(0.75) },
                        normal: { .opacity(1) }
                      })
                      .onClick(() => {
                        this.activeCommentAnnId = ann.id;
                        this.commentDraft = '';
                      })
                  }
                  .width('100%')
                }
              }
              .width('100%')
              .padding(12)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .border({
                width: this.selectedAnnotationId === ann.id ? 1.5 : 0.5,
                color: this.selectedAnnotationId === ann.id ? $r('app.color.accent_border') : $r('app.color.card_border')
              })
            }, (ann: EntryAnnotation) => `ann_${ann.id}_${ann.color}_${ann.updated_at}_${ann.comments?.length ?? 0}`)
          }
        }
        .width('100%')
      }
      .width('100%')
      .layoutWeight(inSheet ? 0 : 1)
      .constraintSize(inSheet ? { maxHeight: 360 } : {})
      .scrollBar(BarState.Off)
    }
    .width('100%')
    .height(inSheet ? undefined : '100%')
    .padding(
      inSheet
        ? { left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 }
        : { left: 12, right: 12, top: this.controller.topAvoidVp + 10, bottom: this.controller.bottomAvoidVp + 12 }
    )
  }

  @Builder
  private notesSheetBuilder() {
    this.notesPanelContentBuilder(true);
  }

  build() {
    if (!this.controller.selectedEntry) {
      Column({ space: 10 }) {
        SymbolGlyph($r('sys.symbol.doc_text'))
          .fontSize(42)
          .fontColor([$r('app.color.text_subtle')])
        Text('讯堰 FeedWeir')
          .fontSize(20)
          .fontWeight(FontWeight.Bold)
          .fontColor($r('app.color.text_main'))
        Text('选择左侧一篇文章开始沉浸阅读')
          .fontSize(13)
          .fontColor($r('app.color.text_muted'))
      }
      .width('100%')
      .height('100%')
      .justifyContent(FlexAlign.Center)
      .backgroundColor($r('app.color.surface_background'))
    } else {
      Stack({ alignContent: Alignment.Top }) {
        Row() {
          HdsTabs({ barPosition: BarPosition.End }) {
            TabContent() {
              Stack({ alignContent: Alignment.Top }) {
                // Content layer (full-bleed edge-to-edge)
                Column() {
                  if (this.controller.readMode === 'embed' && this.isSafeHttpUrl(this.controller.selectedEntry.url)) {
                  Column()
                    .width('100%')
                    .height(this.headerHeight())
                    .backgroundColor($r('app.color.surface_background'))
                  Web({ src: this.controller.selectedEntry.url, controller: this.embedWebController })
                    .layoutWeight(1)
                    .width('100%')
                    .javaScriptAccess(true)
                    .domStorageAccess(true)
                    .darkMode(WebDarkMode.Auto)
                    .backgroundColor($r('app.color.page_background'))
                    .onControllerAttached(() => {
                      this.embedReady = true;
                      this.lastRenderedKey = '';
                      this.rebuildAndLoad(true);
                    })
                    .onDisAppear(() => {
                      this.embedReady = false;
                      this.lastRenderedKey = '';
                    })
                } else {
                  Web({ src: READER_VIRTUAL_URL, controller: this.webController })
                    .layoutWeight(1)
                    .width('100%')
                    .javaScriptAccess(true)
                    .domStorageAccess(false)
                    .darkMode(
                      this.controller.readerTheme === 'dark'
                        ? WebDarkMode.On
                        : this.controller.readerTheme === 'auto'
                          ? WebDarkMode.Auto
                          : WebDarkMode.Off
                    )
                    .backgroundColor(
                      this.isEffectiveDark() ? $r('app.color.page_background') : $r('app.color.surface_background')
                    )
                    .javaScriptProxy({
                      object: this.jsBridge,
                      name: 'feedweirBridge',
                      methodList: ['openImage', 'openExternal', 'openFeed', 'selectAnnotation', 'reportScroll'],
                      controller: this.webController
                    })
                    .onControllerAttached(() => {
                      this.webReady = true;
                      this.lastRenderedKey = '';
                      this.rebuildAndLoad(true);
                    })
                    .onPageEnd(() => {
                      this.consumePendingScrollIfReady();
                    })
                    .onDisAppear(() => {
                      this.webReady = false;
                      this.lastRenderedKey = '';
                    })
                    .onInterceptRequest((event) => {
                      if (!event || !event.request) {
                        return null;
                      }
                      return this.handleInterceptRequest(event.request.getRequestUrl());
                    })
                    .onLoadIntercept((event) => {
                      const reqUrl = event?.data?.getRequestUrl() ?? '';
                      if (!reqUrl || reqUrl.startsWith(READER_VIRTUAL_URL)) {
                        return false;
                      }
                      if (!reqUrl.startsWith('https://feedweir.local/') && this.isSafeHttpUrl(reqUrl)) {
                        this.controller.openExternalUrl(reqUrl);
                      }
                      return true;
                    })
                }
              }
              .width('100%')
              .height('100%')

              // Top gradient blur veil under native HdsNavDestination titleBar or custom md/lg header
              HeaderGradientBlurOverlay({
                headerHeight: this.headerHeight(),
                active: true,
                suppressed: false
              })

              // Custom top bar only for md/lg split panes when native HdsNavDestination titleBar isn't active
              if (!this.useNativeTitleBar) {
                Column() {
                  PageHeader({
                    title: this.controller.selectedEntry.feed_title || '正文阅读',
                    subtitle: '',
                    titleSize: 16,
                    showBack: this.showBack,
                    onBack: () => {
                      this.onBack();
                    },
                    hasTrailing: true,
                    trailingBuilder: (): void => {
                      this.headerTrailingBuilder();
                    }
                  })
                }
                .width('100%')
                .padding({
                  left: Math.max(14, this.controller.leftCutoutVp),
                  right: Math.max(14, this.controller.rightCutoutVp),
                  top: this.controller.topAvoidVp + 6,
                  bottom: 6
                })
              }

              // Delayed subtle floating pill only if detail fetch takes >250ms (no layout jump or green flash)
              if (this.showLoadingPill) {
                Row({ space: 6 }) {
                  LoadingProgress().width(14).height(14).color($r('app.color.text_secondary'))
                  Text(this.controller.loadingStatusText || '正在加载正文...')
                    .fontSize(12)
                    .fontColor($r('app.color.text_secondary'))
                }
                .padding({ left: 12, right: 12, top: 6, bottom: 6 })
                .borderRadius(16)
                .backgroundColor($r('app.color.capsule_bg'))
                .border({ width: 0.5, color: $r('app.color.capsule_border') })
                .margin({ top: this.headerHeight() + 8 })
                .hitTestBehavior(HitTestMode.None)
              }
            }
            .width('100%')
            .height('100%')
          }
          .tabBar(this.readerBottomBarBuilder())
        }
        .barOverlap(true)
        .barHeight(60)
        .divider({ mode: DividerMode.NONE })
        .barFloatingStyle(this.buildReaderBottomTabsStyle())
        .scrollable(false)
        .layoutWeight(1)
        .height('100%')

        if (this.controller.breakpoint === 'lg' && this.controller.notesPanelPinned) {
          Column() {
            this.notesPanelContentBuilder(false);
          }
          .width(320)
          .height('100%')
          .backgroundColor($r('app.color.surface_secondary'))
          .border({ width: { left: 0.5 }, color: $r('app.color.divider') })
        }
      }
      .width('100%')
      .height('100%')

        // Zero-size non-intercepting anchor for Aa typography bindSheet
        Column()
          .width(0)
          .height(0)
          .hitTestBehavior(HitTestMode.None)
          .bindSheet(this.typoSheetOpen, this.typographySheetBuilder(), {
            detents: [SheetSize.FIT_CONTENT],
            dragBar: true,
            showClose: true,
            backgroundColor: $r('app.color.page_background'),
            onDisappear: () => {
              this.typoSheetOpen = false;
            }
          })

        // Zero-size non-intercepting anchor for Annotations/Notes bindSheet
        Column()
          .width(0)
          .height(0)
          .hitTestBehavior(HitTestMode.None)
          .bindSheet(this.notesSheetOpen, this.notesSheetBuilder(), {
            detents: [SheetSize.LARGE, SheetSize.MEDIUM],
            dragBar: true,
            showClose: true,
            backgroundColor: $r('app.color.page_background'),
            onDisappear: () => {
              this.notesSheetOpen = false;
            }
          })
      }
      .width('100%')
      .height('100%')
      .backgroundColor($r('app.color.page_background'))
    }
  }
}
