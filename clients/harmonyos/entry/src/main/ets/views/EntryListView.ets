import { SymbolGlyphModifier } from '@kit.ArkUI';
import {
  HdsSnackBar,
  SnackBarIconType,
  SnackBarOperationType
} from '@kit.UIDesignKit';
import { CachedRemoteImage } from '../components/CachedRemoteImage';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { HeaderGradientBlurOverlay } from '../components/HeaderGradientBlurOverlay';
import { PageHeader } from '../components/PageHeader';
import { RefreshProgressBar } from '../components/RefreshProgressBar';
import { formatRelativeTime } from '../components/RelativeTime';
import { Entry, ReadingListSource, ScopeFilter, Tag } from '../model/Types';
import { AppController } from '../state/AppController';

@ComponentV2
export struct EntryListView {
  @Param @Require controller: AppController;
  @Param mode: ReadingListSource = 'main';
  @Param title: string = '';
  @Param showBack: boolean = false;
  @Param showMenuButton: boolean = false;
  @Param bottomDockPadding: number = 0;
  @Param useNativeTitleBar: boolean = false;
  @Param nativeHeaderHeightVp: number = 0;
  @Param externalScroller: Scroller | undefined = undefined;
  @Event onBack: () => void = () => {};
  @Event onOpenSidebar: () => void = () => {};
  @Event onOpenEntry: (entry: Entry, source: ReadingListSource) => void = () => {};
  @Event onOpenSettings: () => void = () => {};

  @Local private refreshing: boolean = false;
  @Local private pullDownOffset: number = 0;
  @Local private showSearchBar: boolean = false;
  @Local private scrolledDown: boolean = false;

  private readonly listScroller: Scroller = new Scroller();
  private snackBar: HdsSnackBar | null = null;

  private activeScroller(): Scroller {
    return this.externalScroller ?? this.listScroller;
  }

  private activeDataSource() {
    if (this.mode === 'readlater') {
      return this.controller.readLaterDataSource;
    }
    if (this.mode === 'scope') {
      return this.controller.scopeDataSource;
    }
    return this.controller.entryDataSource;
  }

  private activeEntryCount(): number {
    if (this.mode === 'readlater') {
      return this.controller.readLaterListCount;
    }
    if (this.mode === 'scope') {
      return this.controller.scopeEntryCount;
    }
    return this.controller.entryCount;
  }

  private resolvedTitle(): string {
    if (this.title.length > 0) {
      return this.title;
    }
    if (this.mode === 'readlater') {
      return '稍后阅读';
    }
    if (this.mode === 'scope') {
      return this.controller.subScope.label;
    }
    return this.controller.scope.label;
  }

  private resolvedSubtitle(): string {
    const count = this.activeEntryCount();
    if (this.mode === 'readlater') {
      return count > 0 ? `${count} 篇待读` : '暂无收藏文章';
    }
    if (this.mode === 'scope') {
      return `${count} 篇文章`;
    }
    return this.controller.totalUnread > 0 ? `${this.controller.totalUnread} 篇未读` : '已全部读完';
  }

  private activeSearchValue(): string {
    if (this.mode === 'readlater') {
      return this.controller.readLaterSearchQuery;
    }
    if (this.mode === 'scope') {
      return this.controller.subScopeSearchQuery;
    }
    return this.controller.searchQuery;
  }

  private applySearchValue(val: string): void {
    if (this.mode === 'readlater') {
      void this.controller.setReadLaterSearch(val);
    } else if (this.mode === 'scope') {
      void this.controller.setSubScopeSearch(val);
    } else {
      void this.controller.setSearch(val);
    }
  }

  private headerHeight(): number {
    if (this.useNativeTitleBar) {
      return this.nativeHeaderHeightVp > 0 ? this.nativeHeaderHeightVp : this.controller.topAvoidVp + 56;
    }
    const baseTop = this.controller.topAvoidVp + 62;
    const filterRowH = this.mode === 'main' && this.controller.breakpoint === 'sm' ? 48 : 0;
    const searchRowH = this.showSearchBar ? 50 : 0;
    return baseTop + filterRowH + searchRowH;
  }

  private effectiveBottomPad(): number {
    return this.bottomDockPadding > 0 ? this.bottomDockPadding : this.controller.bottomAvoidVp + 16;
  }

  private showUndoSnackBar(message: string, entryId: number, op: 'read' | 'readlater', prevRead: boolean, prevLater: boolean): void {
    try {
      if (!this.snackBar) {
        this.snackBar = new HdsSnackBar(this.getUIContext());
      }
      let undone = false;
      this.snackBar.show(
        {
          iconType: SnackBarIconType.SMALL,
          iconSymbolModifier: new SymbolGlyphModifier(
            op === 'readlater' ? $r('sys.symbol.bookmark_fill') : $r('sys.symbol.checkmark_circle')
          )
        },
        { title: message },
        {
          operationType: SnackBarOperationType.TEXT_ONLY,
          content: '撤销',
          onContentClick: () => {
            if (undone) {
              return;
            }
            undone = true;
            void this.controller.executeUndo({
              entryId,
              op,
              prevRead,
              prevReadLater: prevLater,
              message
            });
          }
        }
      );
    } catch {
      this.controller.showToast(message);
    }
  }

  private activeScopeTarget(): ScopeFilter {
    return this.mode === 'readlater'
      ? { scope: 'readlater', targetId: 0, label: '稍后阅读' }
      : this.mode === 'scope'
        ? this.controller.subScope
        : this.controller.scope;
  }

  private showBatchUndoSnackBar(undoIds: number[], sessionEpoch: number): void {
    if (undoIds.length === 0 || !this.controller.capabilities.mark_unread) {
      return;
    }
    try {
      if (!this.snackBar) {
        this.snackBar = new HdsSnackBar(this.getUIContext());
      }
      let undone = false;
      this.snackBar.show(
        {
          iconType: SnackBarIconType.SMALL,
          iconSymbolModifier: new SymbolGlyphModifier($r('sys.symbol.checkmark_circle'))
        },
        { title: `已将 ${undoIds.length} 篇文章标为已读` },
        {
          operationType: SnackBarOperationType.TEXT_ONLY,
          content: '撤销',
          onContentClick: () => {
            if (undone) {
              return;
            }
            undone = true;
            void this.controller.undoBatchMarkRead(undoIds, sessionEpoch);
          }
        }
      );
    } catch {
      this.controller.showToast(`已将 ${undoIds.length} 篇文章标为已读`);
    }
  }

  private runBatchMarkReadBeforeHours(hours: number): void {
    const scopeTarget = this.activeScopeTarget();
    const epoch = this.controller.currentSessionEpoch();
    const cutoffIso = new Date(Date.now() - hours * 3600 * 1000).toISOString();
    void this.controller.markScopeReadBefore(cutoffIso, scopeTarget).then((undoIds: number[]) => {
      this.showBatchUndoSnackBar(undoIds, epoch);
    });
  }

  @Builder
  private markReadMenuBuilder() {
    Menu() {
      MenuItem({ content: '全部标为已读' })
        .onClick(() => {
          this.confirmMarkAllRead();
        })
      if (this.controller.capabilities.mark_read_published_before) {
        MenuItem({ content: '24 小时前标为已读' })
          .onClick(() => {
            this.runBatchMarkReadBeforeHours(24);
          })
        MenuItem({ content: '7 天前标为已读' })
          .onClick(() => {
            this.runBatchMarkReadBeforeHours(24 * 7);
          })
      }
    }
  }

  private confirmMarkAllRead(): void {
    const scopeTarget = this.activeScopeTarget();
    const count = this.activeEntryCount();
    const epoch = this.controller.currentSessionEpoch();
    this.getUIContext().showAlertDialog({
      title: '确认全部标为已读？',
      message: `将把「${this.resolvedTitle()}」下当前共 ${count} 篇范围文章在服务端标记为已读。`,
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: '取消',
        action: () => {}
      },
      secondaryButton: {
        value: '确认标已读',
        fontColor: $r('app.color.danger_text'),
        action: () => {
          void this.controller.markScopeAllRead(scopeTarget).then((undoIds: number[]) => {
            this.showBatchUndoSnackBar(undoIds, epoch);
          });
        }
      }
    });
  }

  private async runPullRefresh(): Promise<void> {
    this.refreshing = true;
    try {
      await this.controller.syncNow(false);
    } finally {
      this.refreshing = false;
    }
  }

  private refreshIndicatorEffectiveOffset(): number {
    return this.pullDownOffset > 0 ? this.pullDownOffset : (this.refreshing ? 64 : 0);
  }

  private refreshIndicatorTopVp(): number {
    const gap = 10 + this.refreshIndicatorEffectiveOffset();
    return this.headerHeight() + Math.max(4, (gap - 32) / 2);
  }

  private refreshIndicatorOpacity(): number {
    if (this.refreshing) {
      return 1;
    }
    return Math.min(1, Math.max(0, (this.pullDownOffset - 6) / 48));
  }

  private refreshIndicatorScale(): number {
    if (this.refreshing) {
      return 1;
    }
    return 0.65 + 0.35 * this.refreshIndicatorOpacity();
  }

  @Builder
  private emptyRefreshBuilder() {
    Column()
      .width('100%')
      .opacity(0)
      .hitTestBehavior(HitTestMode.None)
  }

  @Builder
  private swipeStartBuilder(entry: Entry) {
    Row() {
      Button() {
        Column({ space: 2 }) {
          SymbolGlyph($r('sys.symbol.checkmark_circle'))
            .fontSize(18)
            .fontColor([$r('app.color.on_accent_text')])
          Text(entry.is_read ? '标未读' : '标已读')
            .fontSize(11)
            .fontColor($r('app.color.on_accent_text'))
        }
      }
      .type(ButtonType.Normal)
      .width(72)
      .height('100%')
      .borderRadius(14)
      .backgroundColor($r('app.color.accent_primary'))
      .stateStyles({
        pressed: { .opacity(0.75) },
        normal: { .opacity(1) }
      })
      .onClick(() => {
        void this.controller.toggleEntryReadWithUndo(entry).then((act) => {
          this.showUndoSnackBar(act.message, act.entryId, act.op, act.prevRead, act.prevReadLater);
        });
      })
    }
    .padding({ right: 8 })
    .height('100%')
  }

  @Builder
  private swipeEndBuilder(entry: Entry) {
    Row() {
      Button() {
        Column({ space: 2 }) {
          if (entry.is_read_later) {
            SymbolGlyph($r('sys.symbol.bookmark'))
              .fontSize(18)
              .fontColor([$r('app.color.on_accent_text')])
          } else {
            SymbolGlyph($r('sys.symbol.bookmark_fill'))
              .fontSize(18)
              .fontColor([$r('app.color.on_accent_text')])
          }
          Text(entry.is_read_later ? '取消稍后' : '稍后读')
            .fontSize(11)
            .fontColor($r('app.color.on_accent_text'))
        }
      }
      .type(ButtonType.Normal)
      .width(72)
      .height('100%')
      .borderRadius(14)
      .backgroundColor($r('app.color.warning_text'))
      .stateStyles({
        pressed: { .opacity(0.75) },
        normal: { .opacity(1) }
      })
      .onClick(() => {
        void this.controller.toggleEntryReadLaterWithUndo(entry).then((act) => {
          this.showUndoSnackBar(act.message, act.entryId, act.op, act.prevRead, act.prevReadLater);
        });
      })
    }
    .padding({ left: 8 })
    .height('100%')
  }

  private entryHasTag(entry: Entry, tagId: number): boolean {
    if (!entry.tags || entry.tags.length === 0) {
      return false;
    }
    return entry.tags.some((t) => t.id === tagId);
  }

  private entryTagsKey(entry: Entry): string {
    if (!entry.tags || entry.tags.length === 0) {
      return '';
    }
    return entry.tags.map((t) => String(t.id)).join(',');
  }

  @Builder
  private entryContextMenuBuilder(entry: Entry) {
    Menu() {
      if (entry.url) {
        MenuItem({ content: '在新页面打开源网页' })
          .onClick(() => {
            this.controller.openExternalUrl(entry.url);
          })
      }

      MenuItem({ content: entry.is_read ? '标记为未读' : '标记为已读' })
        .onClick(() => {
          void this.controller.toggleEntryReadWithUndo(entry).then((act) => {
            this.showUndoSnackBar(act.message, act.entryId, act.op, act.prevRead, act.prevReadLater);
          });
        })

      MenuItem({ content: entry.is_read_later ? '取消稍后阅读 ✓' : '稍后阅读' })
        .onClick(() => {
          void this.controller.toggleEntryReadLaterWithUndo(entry).then((act) => {
            this.showUndoSnackBar(act.message, act.entryId, act.op, act.prevRead, act.prevReadLater);
          });
        })

      ForEach(this.controller.tags, (tag: Tag) => {
        MenuItem({
          content: `标签：# ${tag.name}${this.entryHasTag(entry, tag.id) ? ' ✓' : ''}`
        })
          .onClick(() => {
            void this.controller.toggleEntryTag(entry, tag);
          })
      }, (tag: Tag) => `entry_ctx_tag_${entry.id}_${tag.id}_${this.entryHasTag(entry, tag.id) ? 1 : 0}`)
    }
  }

  @Builder
  private headerTrailingBuilder() {
    Row({ space: 8 }) {
      CircleIconButton({
        symbol: $r('sys.symbol.magnifyingglass'),
        iconSize: IconButtonMetrics.GLYPH_SIZE,
        bgColor: this.showSearchBar ? $r('app.color.accent_soft_bg') : $r('app.color.surface_subtle'),
        iconColor: this.showSearchBar ? $r('app.color.accent_soft_text') : $r('app.color.text_main'),
        label: '搜索文章',
        onTap: () => {
          this.showSearchBar = !this.showSearchBar;
          if (!this.showSearchBar && this.activeSearchValue().length > 0) {
            this.applySearchValue('');
          }
        }
      })

      if (this.activeEntryCount() > 0 && this.mode !== 'readlater') {
        if (this.controller.capabilities.mark_read_published_before) {
          CircleIconButton({
            symbol: $r('sys.symbol.checkmark_circle'),
            iconSize: IconButtonMetrics.GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            label: '批量标已读选项',
            hasMenu: true,
            menuBuilder: (): void => {
              this.markReadMenuBuilder();
            }
          })
        } else {
          CircleIconButton({
            symbol: $r('sys.symbol.checkmark_circle'),
            iconSize: IconButtonMetrics.GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            label: '全部标已读',
            onTap: () => {
              this.confirmMarkAllRead();
            }
          })
        }
      }

      if (this.showMenuButton) {
        CircleIconButton({
          symbol: $r('sys.symbol.gearshape'),
          iconSize: IconButtonMetrics.GLYPH_SIZE,
          bgColor: $r('app.color.surface_subtle'),
          iconColor: $r('app.color.text_secondary'),
          label: '设置',
          onTap: () => {
            this.onOpenSettings();
          }
        })
      }

      if (this.mode === 'main') {
        CircleIconButton({
          symbol: $r('sys.symbol.arrow_clockwise'),
          iconSize: IconButtonMetrics.GLYPH_SIZE,
          bgColor: $r('app.color.surface_subtle'),
          iconColor: $r('app.color.text_secondary'),
          enabledBtn: !this.controller.syncing && !this.controller.refreshRunning,
          label: '刷新',
          onTap: () => {
            if (this.controller.scope.scope === 'feed' && this.controller.scope.targetId > 0) {
              const targetFeed = this.controller.feeds.find((f) => f.id === this.controller.scope.targetId);
              if (targetFeed) {
                void this.controller.refreshSingleFeed(targetFeed, 'list');
                return;
              }
            }
            void this.controller.refreshAllFeedsAndSync();
          }
        })
      }
    }
  }

  @Builder
  private entryCardBuilder(entry: Entry) {
    Column({ space: 8 }) {
      // Meta row: unread dot + site icon + feed title + time + podcast/read-later badges
      Row({ space: 6 }) {
        if (!entry.is_read) {
          Circle({ width: 6, height: 6 })
            .fill($r('app.color.accent_border'))
        }

        CachedRemoteImage({
          controller: this.controller,
          rawUrl: entry.feed_icon_url ?? '',
          refererUrl: entry.url,
          imgWidth: 16,
          imgHeight: 16,
          radius: 4,
          fallbackText: entry.feed_title || 'F'
        })

        Text(entry.feed_title || '订阅源')
          .fontSize(12)
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.text_muted'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)

        if (entry.enclosure_url) {
          SymbolGlyph($r('sys.symbol.headphones'))
            .fontSize(13)
            .fontColor([$r('app.color.accent_soft_text')])
        }

        if (entry.is_read_later) {
          SymbolGlyph($r('sys.symbol.bookmark_fill'))
            .fontSize(13)
            .fontColor([$r('app.color.warning_text')])
        }

        Text(formatRelativeTime(entry.published_at || entry.created_at))
          .fontSize(11)
          .fontColor($r('app.color.text_subtle'))
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      // Title + summary + optional cached thumbnail
      Row({ space: 12 }) {
        Column({ space: 5 }) {
          Text(entry.title || '(无标题)')
            .fontSize(16)
            .lineHeight(22)
            .fontWeight(entry.is_read ? FontWeight.Normal : FontWeight.Bold)
            .fontColor(entry.is_read ? $r('app.color.text_secondary') : $r('app.color.text_main'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')

          if (entry.summary) {
            Text(entry.summary)
              .fontSize(13)
              .lineHeight(18)
              .fontColor($r('app.color.text_muted'))
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        if (entry.thumbnail_url) {
          CachedRemoteImage({
            controller: this.controller,
            rawUrl: entry.thumbnail_url,
            refererUrl: entry.url,
            imgWidth: 76,
            imgHeight: 76,
            radius: 10,
            fallbackText: ''
          })
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
    }
    .width('100%')
    .padding(14)
    .borderRadius(14)
    .backgroundColor(
      this.controller.selectedEntry?.id === entry.id && this.controller.breakpoint !== 'sm'
        ? $r('app.color.surface_selected')
        : $r('app.color.surface_background')
    )
    .border({ width: 0.5, color: $r('app.color.card_border') })
    .bindContextMenu(
      this.entryContextMenuBuilder(entry),
      this.controller.breakpoint === 'sm' ? ResponseType.LongPress : ResponseType.RightClick
    )
  }

  build() {
    Stack({ alignContent: Alignment.Top }) {
      Refresh({ refreshing: this.refreshing!!, builder: this.emptyRefreshBuilder() }) {
        List({ space: 10, scroller: this.activeScroller() }) {
          // Top transparent spacer avoids contentStartOffset + bindToScrollable deadzones
          ListItem()
            .width('100%')
            .height(this.headerHeight())
            .hitTestBehavior(HitTestMode.None)

          if (this.controller.lastSyncError) {
            ListItem() {
              Row({ space: 8 }) {
                SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
                  .fontSize(16)
                  .fontColor([$r('app.color.warning_text')])
                Text(`同步提示：${this.controller.lastSyncError}`)
                  .fontSize(12)
                  .fontColor($r('app.color.warning_text'))
                  .layoutWeight(1)
              }
              .width('100%')
              .padding(12)
              .borderRadius(12)
              .backgroundColor($r('app.color.warning_soft_bg'))
            }
            .padding({ left: 12, right: 12 })
          }

          if (this.activeEntryCount() === 0) {
            if (!(this.mode === 'scope' && this.controller.loadingSubScope)) {
              ListItem() {
                Column({ space: 12 }) {
                  if (this.mode === 'readlater') {
                    SymbolGlyph($r('sys.symbol.bookmark'))
                      .fontSize(40)
                      .fontColor([$r('app.color.text_subtle')])
                  } else {
                    SymbolGlyph($r('sys.symbol.doc_text'))
                      .fontSize(40)
                      .fontColor([$r('app.color.text_subtle')])
                  }

                  Text(
                    this.controller.syncing
                      ? '正在同步文章...'
                      : this.mode === 'readlater'
                        ? '稍后阅读列表还是空的'
                        : '当前视图暂无文章'
                  )
                    .fontSize(15)
                    .fontWeight(FontWeight.Medium)
                    .fontColor($r('app.color.text_muted'))

                  if (!this.controller.syncing) {
                    Button('立即同步')
                      .type(ButtonType.Normal)
                      .fontSize(13)
                      .height(40)
                      .padding({ left: 20, right: 20 })
                      .borderRadius(20)
                      .backgroundColor($r('app.color.accent_soft_bg'))
                      .fontColor($r('app.color.accent_soft_text'))
                      .stateStyles({
                        pressed: { .opacity(0.75) },
                        normal: { .opacity(1) }
                      })
                      .onClick(() => {
                        void this.controller.syncNow(false);
                      })
                  }
                }
                .width('100%')
                .padding({ top: 72, bottom: 72 })
                .justifyContent(FlexAlign.Center)
              }
            }
          } else {
            LazyForEach(this.activeDataSource(), (entry: Entry) => {
              ListItem() {
                this.entryCardBuilder(entry)
              }
              .padding({
                left: Math.max(12, this.controller.leftCutoutVp),
                right: Math.max(12, this.controller.rightCutoutVp)
              })
              .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
              .swipeAction({
                start: {
                  builder: () => {
                    this.swipeStartBuilder(entry);
                  }
                },
                end: {
                  builder: () => {
                    this.swipeEndBuilder(entry);
                  }
                }
              })
              .onClick(() => {
                this.onOpenEntry(entry, this.mode);
              })
            }, (entry: Entry) => `${entry.id}_${entry.is_read}_${entry.is_read_later}_${entry.thumbnail_url ?? ''}_${this.entryTagsKey(entry)}`)
          }

          // Bottom clearance spacer for floating HdsTabs / miniBar
          ListItem()
            .width('100%')
            .height(this.effectiveBottomPad())
            .hitTestBehavior(HitTestMode.None)
        }
        .width('100%')
        .height('100%')
        .cachedCount(6)
        .scrollBar(BarState.Off)
        .edgeEffect(EdgeEffect.Spring, { alwaysEnabled: true })
        .onDidScroll(() => {
          const y = this.activeScroller().currentOffset()?.yOffset ?? 0;
          const next = Number.isFinite(y) && y > 8;
          if (next !== this.scrolledDown) {
            this.scrolledDown = next;
          }
        })
      }
      .width('100%')
      .height('100%')
      .refreshOffset(64)
      .pullToRefresh(true)
      .onOffsetChange((offset: number) => {
        this.pullDownOffset = Number.isFinite(offset) && offset > 0 ? offset : 0;
      })
      .onRefreshing(() => {
        void this.runPullRefresh();
      })

      HeaderGradientBlurOverlay({
        headerHeight: this.headerHeight(),
        active: this.scrolledDown,
        suppressed: this.refreshing || this.pullDownOffset > 2
      })

      if (this.controller.breakpoint === 'sm' || this.controller.refreshTarget === 'list') {
        RefreshProgressBar({
          controller: this.controller,
          topOffsetVp: this.headerHeight()
        })
      }

      if (this.refreshing || this.pullDownOffset > 6) {
        Column() {
          LoadingProgress()
            .width(32)
            .height(32)
            .color($r('sys.color.icon_primary'))
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)
        .margin({ top: this.refreshIndicatorTopVp() })
        .opacity(this.refreshIndicatorOpacity())
        .scale({ x: this.refreshIndicatorScale(), y: this.refreshIndicatorScale() })
        .hitTestBehavior(HitTestMode.None)
      }

      // Floating header chrome above list (disabled on phone when native HdsNavigation titleBar owns the top chrome)
      if (!this.useNativeTitleBar) {
        Column({ space: 6 }) {
          Row({ space: 8 }) {
            if (this.showMenuButton && !this.showBack) {
              CircleIconButton({
                symbol: $r('sys.symbol.line_3_horizontal'),
                iconSize: IconButtonMetrics.GLYPH_SIZE,
                bgColor: $r('app.color.surface_subtle'),
                label: '展开目录',
                onTap: () => {
                  this.onOpenSidebar();
                }
              })
            }

            PageHeader({
              title: this.resolvedTitle(),
              subtitle: this.resolvedSubtitle(),
              titleSize: 20,
              showBack: this.showBack,
              onBack: () => {
                this.onBack();
              },
              hasTrailing: true,
              trailingBuilder: (): void => {
                this.headerTrailingBuilder();
              }
            })
              .layoutWeight(1)
          }
          .width('100%')

          if (this.mode === 'main' && this.controller.breakpoint === 'sm') {
            Row({ space: 8 }) {
              Button('未读')
                .type(ButtonType.Capsule)
                .fontSize(13)
                .height(40)
                .padding({ left: 16, right: 16 })
                .backgroundColor(
                  this.controller.scope.scope === 'unread'
                    ? $r('app.color.accent_primary')
                    : $r('app.color.surface_subtle')
                )
                .fontColor(
                  this.controller.scope.scope === 'unread'
                    ? $r('app.color.on_accent_text')
                    : $r('app.color.text_secondary')
                )
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.setScopeFilter({ scope: 'unread', targetId: 0, label: '阅读' });
                })

              Button('全部文章')
                .type(ButtonType.Capsule)
                .fontSize(13)
                .height(40)
                .padding({ left: 16, right: 16 })
                .backgroundColor(
                  this.controller.scope.scope === 'all'
                    ? $r('app.color.accent_primary')
                    : $r('app.color.surface_subtle')
                )
                .fontColor(
                  this.controller.scope.scope === 'all'
                    ? $r('app.color.on_accent_text')
                    : $r('app.color.text_secondary')
                )
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.setScopeFilter({ scope: 'all', targetId: 0, label: '全部文章' });
                })
            }
            .width('100%')
            .constraintSize({ minHeight: 40 })
          }

          if (this.showSearchBar) {
            Search({ value: this.activeSearchValue(), placeholder: '搜索标题或摘要...' })
              .height(40)
              .fontColor($r('app.color.text_main'))
              .placeholderColor($r('app.color.text_muted'))
              .searchIcon({ color: $r('app.color.text_muted') })
              .backgroundColor($r('app.color.surface_background'))
              .border({ width: 0.5, color: $r('app.color.card_border') })
              .onChange((val: string) => {
                this.applySearchValue(val);
              })
          }
        }
        .width('100%')
        .padding({
          left: Math.max(14, this.controller.leftCutoutVp),
          right: Math.max(14, this.controller.rightCutoutVp),
          top: this.controller.topAvoidVp + 6,
          bottom: 6
        })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.page_background'))
  }
}
