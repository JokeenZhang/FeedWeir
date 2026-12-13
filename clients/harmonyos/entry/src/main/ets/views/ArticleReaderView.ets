import { webview } from '@kit.ArkWeb';
import { DividerMode, hdsMaterial, HdsTabs, HdsTabsFloatingStyle } from '@kit.UIDesignKit';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { HeaderGradientBlurOverlay } from '../components/HeaderGradientBlurOverlay';
import { PageHeader } from '../components/PageHeader';
import { Entry, ReadMode, ReaderTheme } from '../model/Types';
import { AppController } from '../state/AppController';

const READER_VIRTUAL_URL = 'https://feedweir.local/reader.html';

class ReaderJsBridge {
  private onImages: (idx: number, rawUrlsJson: string) => void;
  private onLink: (url: string) => void;

  constructor(
    onImages: (idx: number, rawUrlsJson: string) => void,
    onLink: (url: string) => void
  ) {
    this.onImages = onImages;
    this.onLink = onLink;
  }

  openImage(idx: number, rawUrlsJson: string): void {
    this.onImages(idx, rawUrlsJson);
  }

  openExternal(url: string): void {
    this.onLink(url);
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

  @Local private typoSheetOpen: boolean = false;
  @Local private showLoadingPill: boolean = false;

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
    'controller.readMode',
    'controller.readerTheme',
    'controller.fontSize',
    'controller.lineHeight',
    'controller.isDarkMode'
  )
  onReaderStateChanged(): void {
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
      barWidth: { smallWidth: 328, mediumWidth: 344, largeWidth: 344 },
      barSideMargin: 16,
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

  private sanitizeAndRewriteHtml(rawHtml: string, articleUrl: string): string {
    if (!rawHtml) {
      return '';
    }
    let clean = rawHtml
      .replace(/<(script|iframe|object|embed|style|form|noscript|svg|math)\b[\s\S]*?<\/\1>/gi, '')
      .replace(/<(meta|base|link|input|button|textarea|select|iframe|object|embed|script)\b[^>]*\/?>/gi, '')
      .replace(/\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
      .replace(/(href|src|poster)\s*=\s*(["'])\s*(?:javascript|vbscript|data\s*:\s*text\/html):[\s\S]*?\2/gi, '$1=$2#$2');

    // Route external images through virtual local proxy -> MediaCache + Bearer auth
    clean = clean.replace(
      /(<img\b[^>]*?\bsrc\s*=\s*)(["'])(https?:\/\/[^"']+)\2/gi,
      (_match: string, prefix: string, quote: string, origUrl: string) => {
        const refPart = articleUrl ? `&ref=${encodeURIComponent(articleUrl)}` : '';
        const proxied = `https://feedweir.local/api/media/proxy?url=${encodeURIComponent(origUrl)}${refPart}`;
        return `${prefix}${quote}${proxied}${quote}`;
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
    article { max-width: 720px; margin: 0 auto; }
    h1.fw-title { font-size: 1.44em; line-height: 1.34; font-weight: 700; margin: 0 0 12px 0; }
    .meta {
      font-size: 0.78em;
      color: ${muted};
      padding-bottom: 14px;
      margin-bottom: 20px;
      border-bottom: 1px solid rgba(128,128,128,0.22);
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
      ${this.escapeHtml(entry.feed_title || '')}${entry.author ? ` · ${this.escapeHtml(entry.author)}` : ''}${entry.published_at ? ` · ${this.escapeHtml(entry.published_at.substring(0, 16).replace('T', ' '))}` : ''}
    </div>
    <div id="fw-content">${bodyHtml}</div>
  </article>
  <script nonce="${nonce}">
    (function() {
      var imgs = Array.prototype.slice.call(document.querySelectorAll('#fw-content img'));
      var urls = imgs.map(function(img) {
        return img.getAttribute('src') || img.getAttribute('data-src') || '';
      }).filter(Boolean);
      imgs.forEach(function(img, index) {
        img.addEventListener('click', function(ev) {
          ev.preventDefault();
          ev.stopPropagation();
          if (window.feedweirBridge && urls.length > 0) {
            window.feedweirBridge.openImage(index, JSON.stringify(urls));
          }
        });
      });
      document.addEventListener('click', function(ev) {
        var el = ev.target;
        while (el && el.tagName !== 'A' && el.tagName !== 'IMG') {
          el = el.parentElement;
        }
        if (el && el.tagName === 'A' && el.getAttribute) {
          var href = el.getAttribute('href') || '';
          if (href && /^https?:\\/\\//i.test(href) && window.feedweirBridge) {
            ev.preventDefault();
            window.feedweirBridge.openExternal(href);
          }
        }
      });
    })();
  </script>
</body>
</html>`;
  }

  private rebuildAndLoad(force: boolean = false): void {
    const entry = this.controller.selectedEntry;
    if (!entry) {
      this.lastRenderedKey = '';
      return;
    }
    const renderKey =
      `${entry.id}|${this.controller.readMode}|${this.controller.readerTheme}|` +
      `${this.controller.isDarkMode}|${this.controller.fontSize}|${this.controller.lineHeight}|` +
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
    if (mode === 'fulltext' && this.controller.selectedEntry && !this.controller.selectedEntry.has_fulltext) {
      void this.controller.fetchFulltextForSelected();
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
            void this.controller.fetchFulltextForSelected();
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

        if (this.controller.selectedEntry.url) {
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
          symbol: $r('sys.symbol.character'),
          iconSize: 25,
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
      this.controller.readerTheme = theme;
    })
  }

  @Builder
  private typographySheetBuilder() {
    Column({ space: 18 }) {
      PageHeader({
        title: '阅读排版与主题',
        subtitle: `当前模式：${this.readModeLabel()}`,
        titleSize: 18
      })

      // Content mode selector
      Row({ space: 8 }) {
        ForEach(['feed', 'fulltext', 'embed'] as ReadMode[], (m: ReadMode) => {
          Button(m === 'feed' ? '订阅源正文' : m === 'fulltext' ? '网页全文' : '内嵌原网页')
            .type(ButtonType.Normal)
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
            this.controller.fontSize = Math.max(14, this.controller.fontSize - 1);
          }
        })
        Slider({ value: this.controller.fontSize, min: 14, max: 24, step: 1 })
          .layoutWeight(1)
          .trackColor($r('app.color.surface_subtle'))
          .selectedColor($r('app.color.accent_primary'))
          .blockColor($r('app.color.accent_primary'))
          .onChange((val: number) => {
            this.controller.fontSize = Math.round(val);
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
        Slider({ value: this.controller.lineHeight * 100, min: 140, max: 210, step: 5 })
          .layoutWeight(1)
          .trackColor($r('app.color.surface_subtle'))
          .selectedColor($r('app.color.accent_primary'))
          .blockColor($r('app.color.accent_primary'))
          .onChange((val: number) => {
            this.controller.lineHeight = Math.round(val) / 100;
          })
        Text(this.controller.lineHeight.toFixed(2))
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.text_main'))
          .width(38)
          .textAlign(TextAlign.End)
      }
      .width('100%')
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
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
                      methodList: ['openImage', 'openExternal'],
                      controller: this.webController
                    })
                    .onControllerAttached(() => {
                      this.webReady = true;
                      this.lastRenderedKey = '';
                      this.rebuildAndLoad(true);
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
                  Text('正在加载正文...')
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
      }
      .width('100%')
      .height('100%')
      .backgroundColor($r('app.color.page_background'))
    }
  }
}
