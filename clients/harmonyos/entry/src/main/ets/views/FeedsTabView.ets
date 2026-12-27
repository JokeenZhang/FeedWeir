import { CachedRemoteImage } from '../components/CachedRemoteImage';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { FolderTagManageSheet } from '../components/FolderTagManageSheet';
import { HeaderGradientBlurOverlay } from '../components/HeaderGradientBlurOverlay';
import { PageHeader } from '../components/PageHeader';
import { RefreshProgressBar } from '../components/RefreshProgressBar';
import { Feed, FeedDefaultView, FeedMarginNotesMode, Folder, ScopeFilter, Tag } from '../model/Types';
import { AppController } from '../state/AppController';

/**
 * Tab 1 on phones ('sm'): structured directory of smart scopes, tags, collapsible folders, and feeds.
 */
@ComponentV2
export struct FeedsTabView {
  @Param @Require controller: AppController;
  @Param bottomDockPadding: number = 0;
  @Param useNativeTitleBar: boolean = false;
  @Param nativeHeaderHeightVp: number = 0;
  @Param externalScroller: Scroller | undefined = undefined;
  @Event onOpenScope: (next: ScopeFilter) => void = () => {};

  @Local private refreshing: boolean = false;
  @Local private pullDownOffset: number = 0;
  @Local private scrolledDown: boolean = false;
  @Local private addSheetOpen: boolean = false;
  @Local private feedUrlInput: string = '';
  @Local private addingFeed: boolean = false;
  @Local private manageSheetOpen: boolean = false;

  private readonly listScroller: Scroller = new Scroller();

  aboutToAppear(): void {
    if (this.controller.highlightFeedId > 0) {
      this.scrollToHighlightedFeed();
    }
  }

  @Monitor('controller.scrollToFeedSeq')
  onScrollToFeed(): void {
    this.scrollToHighlightedFeed();
  }

  private scrollToHighlightedFeed(): void {
    const targetId = this.controller.highlightFeedId;
    if (targetId <= 0) {
      return;
    }
    const targetFeed = this.controller.feeds.find((f) => f.id === targetId);
    if (!targetFeed) {
      return;
    }
    const baseOffset = 2 + (this.controller.tags.length > 0 ? 1 : 0);
    let listIdx = -1;
    if (targetFeed.folder_id !== null) {
      const fIdx = this.controller.folders.findIndex((f) => f.id === targetFeed.folder_id);
      if (fIdx >= 0) {
        listIdx = baseOffset + fIdx;
      }
    } else if (this.feedsInFolder(null).length > 0) {
      listIdx = baseOffset + this.controller.folders.length;
    }
    if (listIdx >= 0) {
      setTimeout(() => {
        try {
          this.activeScroller().scrollToIndex(listIdx, true, ScrollAlign.CENTER);
        } catch {
          // ignore if list not attached yet
        }
      }, 80);
    }
  }

  private activeScroller(): Scroller {
    return this.externalScroller ?? this.listScroller;
  }

  private headerHeight(): number {
    if (this.useNativeTitleBar) {
      return this.nativeHeaderHeightVp > 0 ? this.nativeHeaderHeightVp : this.controller.topAvoidVp + 56;
    }
    return this.controller.topAvoidVp + 62;
  }

  private isFolderCollapsed(folderId: number): boolean {
    return this.controller.collapsedFolderIds.indexOf(folderId) >= 0;
  }

  private toggleFolderCollapsed(folderId: number): void {
    this.controller.toggleFolderCollapsed(folderId);
  }

  private feedsInFolder(folderId: number | null): Feed[] {
    return this.controller.feeds.filter((f) => (f.folder_id ?? null) === folderId);
  }

  private folderUnreadCount(folderId: number): number {
    let total = 0;
    const items = this.feedsInFolder(folderId);
    for (let i = 0; i < items.length; i++) {
      total += items[i].unread_count;
    }
    return total;
  }

  private async submitFeed(): Promise<void> {
    const clean = this.feedUrlInput.trim();
    if (!clean) {
      return;
    }
    this.addingFeed = true;
    try {
      await this.controller.subscribeFeedUrl(clean);
      this.feedUrlInput = '';
      this.addSheetOpen = false;
    } catch (err) {
      this.controller.showToast((err as Error).message || '添加订阅失败');
    } finally {
      this.addingFeed = false;
    }
  }

  private async runRefreshAll(): Promise<void> {
    this.refreshing = true;
    try {
      await this.controller.refreshAllFeedsAndSync();
    } finally {
      this.refreshing = false;
    }
  }

  private refreshIndicatorEffectiveOffset(): number {
    return this.pullDownOffset > 0 ? this.pullDownOffset : (this.refreshing ? 64 : 0);
  }

  private refreshIndicatorTopVp(): number {
    const gap = 12 + this.refreshIndicatorEffectiveOffset();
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
  private trailingActionsBuilder() {
    Row({ space: 8 }) {
      CircleIconButton({
        symbol: $r('sys.symbol.folder_badge_plus'),
        iconSize: IconButtonMetrics.GLYPH_SIZE,
        bgColor: $r('app.color.surface_subtle'),
        iconColor: $r('app.color.text_main'),
        label: '管理文件夹与标签',
        onTap: () => {
          this.manageSheetOpen = true;
        }
      })

      CircleIconButton({
        symbol: $r('sys.symbol.plus'),
        iconSize: IconButtonMetrics.GLYPH_SIZE,
        bgColor: $r('app.color.accent_soft_bg'),
        iconColor: $r('app.color.accent_soft_text'),
        label: '添加订阅源',
        onTap: () => {
          this.addSheetOpen = true;
        }
      })

      CircleIconButton({
        symbol: $r('sys.symbol.arrow_clockwise'),
        iconSize: IconButtonMetrics.GLYPH_SIZE,
        bgColor: $r('app.color.surface_subtle'),
        iconColor: $r('app.color.text_main'),
        enabledBtn: !this.controller.syncing && !this.controller.refreshRunning,
        label: '刷新全部订阅源',
        onTap: () => {
          void this.runRefreshAll();
        }
      })
    }
  }

  @Builder
  private addFeedSheetBuilder() {
    Column({ space: 16 }) {
      PageHeader({
        title: '添加新订阅',
        subtitle: '支持 RSS / Atom 地址或网站首页链接',
        titleSize: 18,
        showBack: false,
        hasTrailing: false
      })

      TextInput({ placeholder: 'https://example.com/feed.xml', text: this.feedUrlInput })
        .width('100%')
        .height(44)
        .fontSize(14)
        .fontColor($r('app.color.text_main'))
        .placeholderColor($r('app.color.text_muted'))
        .caretColor($r('app.color.accent_border'))
        .selectedBackgroundColor($r('app.color.accent_soft_bg'))
        .backgroundColor($r('app.color.input_background'))
        .borderRadius(12)
        .border({ width: 1, color: $r('app.color.input_border') })
        .stateStyles({
          focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
          normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
        })
        .onChange((val: string) => {
          this.feedUrlInput = val;
        })

      Button(this.addingFeed ? '正在解析并订阅...' : '确认订阅')
        .width('100%')
        .height(44)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .borderRadius(12)
        .backgroundColor($r('app.color.accent_primary'))
        .fontColor($r('app.color.on_accent_text'))
        .enabled(!this.addingFeed && this.feedUrlInput.trim().length > 0)
        .stateStyles({
          pressed: { .opacity(0.75) },
          disabled: { .opacity(0.45) },
          normal: { .opacity(1) }
        })
        .onClick(() => {
          void this.submitFeed();
        })
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }

  private switchFeedViewWithBackfillPrompt(feed: Feed, nextView: FeedDefaultView): void {
    void this.controller.updateFeedDefaultView(feed, nextView).then((updated) => {
      if (!updated) {
        return;
      }
      if (nextView === 'fulltext') {
        this.getUIContext().showAlertDialog({
          title: '已启用全文阅读模式',
          message: `是否为「${updated.title}」的历史文章排队补抓网页全文（最近 30 篇）？`,
          autoCancel: true,
          alignment: DialogAlignment.Center,
          primaryButton: {
            value: '仅对新文章生效',
            action: () => {}
          },
          secondaryButton: {
            value: '补抓历史全文',
            action: () => {
              void this.controller.backfillFeedFulltext(updated, 30);
            }
          }
        });
      } else {
        this.controller.showToast(`已调整「${updated.title}」阅读模式`);
      }
    });
  }

  private confirmMarkFeedRead(feed: Feed): void {
    this.getUIContext().showAlertDialog({
      title: '确认标为已读？',
      message: `将把「${feed.title || feed.feed_url}」下的全部未读文章标为已读。`,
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
          void this.controller.markScopeAllRead({
            scope: 'feed',
            targetId: feed.id,
            label: feed.title || feed.feed_url
          });
        }
      }
    });
  }

  private confirmUnsubscribeFeed(feed: Feed): void {
    this.getUIContext().showAlertDialog({
      title: '确认退订订阅源？',
      message: `将退订「${feed.title || feed.feed_url}」并清理未受保护文章，后续重新导入仍可恢复。`,
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: '取消',
        action: () => {}
      },
      secondaryButton: {
        value: '确认退订',
        fontColor: $r('app.color.danger_text'),
        action: () => {
          void this.controller.unsubscribeFeed(feed);
        }
      }
    });
  }

  @Builder
  private feedContextMenuBuilder(feed: Feed) {
    Menu() {
      MenuItem({ content: '立即刷新' })
        .onClick(() => {
          void this.controller.refreshSingleFeed(feed);
        })

      MenuItem({ content: '全部标为已读' })
        .onClick(() => {
          this.confirmMarkFeedRead(feed);
        })

      MenuItem({ content: feed.is_pinned ? '取消置顶' : '置顶订阅' })
        .onClick(() => {
          void this.controller.toggleFeedPin(feed);
        })

      MenuItem({
        content: feed.default_view === 'fulltext' ? '恢复跟随全局视图' : '默认获取网页全文'
      })
        .onClick(() => {
          const nextView: FeedDefaultView = feed.default_view === 'fulltext' ? 'global' : 'fulltext';
          this.switchFeedViewWithBackfillPrompt(feed, nextView);
        })

      MenuItem({ content: '补抓历史全文（30篇）' })
        .onClick(() => {
          void this.controller.backfillFeedFulltext(feed, 30);
        })

      MenuItem({
        content: `侧边备注：${feed.margin_notes_mode === 'on' ? '已开启→关闭' : feed.margin_notes_mode === 'off' ? '已关闭→跟随全局' : '跟随全局→开启'}`
      })
        .onClick(() => {
          const nextMode: FeedMarginNotesMode =
            feed.margin_notes_mode === 'on'
              ? 'off'
              : feed.margin_notes_mode === 'off'
                ? 'global'
                : 'on';
          void this.controller.updateFeedMarginNotesMode(feed, nextMode);
        })

      MenuItem({ content: '退订此订阅源' })
        .onClick(() => {
          this.confirmUnsubscribeFeed(feed);
        })
    }
  }

  @Builder
  private feedRowBuilder(feed: Feed) {
    Row({ space: 10 }) {
      CachedRemoteImage({
        controller: this.controller,
        rawUrl: feed.icon_url ?? '',
        refererUrl: feed.site_url || feed.feed_url,
        imgWidth: 24,
        imgHeight: 24,
        radius: 6,
        fallbackText: feed.title || 'F'
      })

      Column({ space: 2 }) {
        Text(feed.title || feed.feed_url)
          .fontSize(14)
          .fontWeight(feed.unread_count > 0 ? FontWeight.Medium : FontWeight.Normal)
          .fontColor($r('app.color.text_main'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (feed.last_error) {
          Text(feed.last_error)
            .fontSize(11)
            .fontColor($r('app.color.danger_text'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)

      if (feed.is_pinned) {
        SymbolGlyph($r('sys.symbol.pin_fill'))
          .fontSize(13)
          .fontColor([$r('app.color.accent_soft_text')])
      }

      if (feed.last_error) {
        SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
          .fontSize(15)
          .fontColor([$r('app.color.warning_text')])
      }

      if (feed.unread_count > 0) {
        Text(String(feed.unread_count))
          .fontSize(11)
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.accent_soft_text'))
          .backgroundColor($r('app.color.accent_soft_bg'))
          .padding({ left: 8, right: 8, top: 2, bottom: 2 })
          .borderRadius(10)
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 46 })
    .padding({ left: 14, right: 14, top: 8, bottom: 8 })
    .borderRadius(10)
    .backgroundColor(
      this.controller.highlightFeedId === feed.id
        ? $r('app.color.surface_selected')
        : Color.Transparent
    )
    .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
    .bindContextMenu(this.feedContextMenuBuilder(feed), ResponseType.LongPress)
    .onClick(() => {
      this.onOpenScope({ scope: 'feed', targetId: feed.id, label: feed.title || feed.feed_url });
    })
  }

  build() {
    Stack({ alignContent: Alignment.Top }) {
      Refresh({ refreshing: this.refreshing!!, builder: this.emptyRefreshBuilder() }) {
        List({ space: 12, scroller: this.activeScroller() }) {
          ListItem()
            .width('100%')
            .height(this.headerHeight())
            .hitTestBehavior(HitTestMode.None)

          // Smart "All Articles" overview card
          ListItem() {
            Row({ space: 12 }) {
              Column() {
                SymbolGlyph($r('sys.symbol.doc_text_fill'))
                  .fontSize(18)
                  .fontColor([$r('app.color.accent_soft_text')])
              }
              .width(36)
              .height(36)
              .borderRadius(10)
              .backgroundColor($r('app.color.accent_soft_bg'))
              .justifyContent(FlexAlign.Center)

              Column({ space: 2 }) {
                Text('全部文章')
                  .fontSize(15)
                  .fontWeight(FontWeight.Bold)
                  .fontColor($r('app.color.text_main'))
                Text(`共 ${this.controller.totalEntries} 篇 · ${this.controller.totalUnread} 篇未读`)
                  .fontSize(12)
                  .fontColor($r('app.color.text_muted'))
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

      SymbolGlyph($r('sys.symbol.chevron_right'))
        .fontSize(18)
        .fontColor([$r('app.color.text_subtle')])
            }
            .width('100%')
            .padding(14)
            .borderRadius(14)
            .backgroundColor($r('app.color.surface_background'))
            .border({ width: 0.5, color: $r('app.color.card_border') })
            .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
            .onClick(() => {
              this.onOpenScope({ scope: 'all', targetId: 0, label: '全部文章' });
            })
          }
          .padding({ left: 12, right: 12 })

          // Tag chips horizontal bar (explicit Alignment.Start per UI QA rules)
          if (this.controller.tags.length > 0) {
            ListItem() {
              Scroll() {
                Row({ space: 8 }) {
                  ForEach(this.controller.tags, (tag: Tag) => {
                    Button(`# ${tag.name}`)
                      .type(ButtonType.Capsule)
                      .fontSize(12)
                      .height(34)
                      .padding({ left: 12, right: 12 })
                      .backgroundColor($r('app.color.surface_background'))
                      .fontColor($r('app.color.text_secondary'))
                      .border({ width: 0.5, color: $r('app.color.card_border') })
                      .stateStyles({
                        pressed: { .opacity(0.75) },
                        normal: { .opacity(1) }
                      })
                      .onClick(() => {
                        this.onOpenScope({ scope: 'tag', targetId: tag.id, label: `# ${tag.name}` });
                      })
                  }, (tag: Tag) => `tag_${tag.id}`)
                }
                .padding({ left: 12, right: 12 })
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .align(Alignment.Start)
              .width('100%')
            }
          }

          // Folders with nested feeds
          ForEach(this.controller.folders, (folder: Folder) => {
            ListItem() {
              Column() {
                Row({ space: 8 }) {
                  Button({ type: ButtonType.Circle }) {
                    if (this.isFolderCollapsed(folder.id)) {
                      SymbolGlyph($r('sys.symbol.chevron_right'))
                        .fontSize(18)
                        .fontColor([$r('app.color.text_muted')])
                    } else {
                      SymbolGlyph($r('sys.symbol.chevron_down'))
                        .fontSize(18)
                        .fontColor([$r('app.color.text_muted')])
                    }
                  }
                  .width(40)
                  .height(40)
                  .backgroundColor(Color.Transparent)
                  .accessibilityText('展开或折叠文件夹')
                  .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.94 })
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    this.toggleFolderCollapsed(folder.id);
                  })

                  Row({ space: 6 }) {
                    SymbolGlyph($r('sys.symbol.folder_fill'))
                      .fontSize(16)
                      .fontColor([$r('app.color.accent_soft_text')])
                    Text(folder.name)
                      .fontSize(14)
                      .fontWeight(FontWeight.Bold)
                      .fontColor($r('app.color.text_main'))
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    if (this.folderUnreadCount(folder.id) > 0) {
                      Text(String(this.folderUnreadCount(folder.id)))
                        .fontSize(11)
                        .fontColor($r('app.color.text_muted'))
                    }
                  }
                  .layoutWeight(1)
                  .constraintSize({ minHeight: 40 })
                  .borderRadius(8)
                  .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                  .onClick(() => {
                    this.onOpenScope({ scope: 'folder', targetId: folder.id, label: folder.name });
                  })
                }
                .width('100%')
                .padding({ left: 6, right: 14, top: 4, bottom: 4 })

                if (!this.isFolderCollapsed(folder.id)) {
                  ForEach(this.feedsInFolder(folder.id), (feed: Feed) => {
                    Divider().color($r('app.color.divider')).strokeWidth(0.5).margin({ left: 48 })
                    this.feedRowBuilder(feed)
                  }, (feed: Feed) => `fld_${folder.id}_feed_${feed.id}_${feed.unread_count}_${feed.is_pinned ? 1 : 0}_${feed.default_view}_${feed.margin_notes_mode ?? 'global'}_${feed.last_error}`)
                }
              }
              .width('100%')
              .borderRadius(14)
              .backgroundColor($r('app.color.surface_background'))
              .border({ width: 0.5, color: $r('app.color.card_border') })
            }
            .padding({ left: 12, right: 12 })
          }, (folder: Folder) => `dir_folder_${folder.id}`)

          // Ungrouped feeds section
          if (this.feedsInFolder(null).length > 0) {
            ListItem() {
              Column() {
                Row() {
                  Text('未分类订阅源')
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor($r('app.color.text_muted'))
                }
                .width('100%')
                .padding({ left: 14, right: 14, top: 10, bottom: 4 })

                ForEach(this.feedsInFolder(null), (feed: Feed, idx: number) => {
                  if (idx > 0) {
                    Divider().color($r('app.color.divider')).strokeWidth(0.5).margin({ left: 48 })
                  }
                  this.feedRowBuilder(feed)
                }, (feed: Feed) => `ungrouped_feed_${feed.id}_${feed.unread_count}_${feed.is_pinned ? 1 : 0}_${feed.default_view}_${feed.margin_notes_mode ?? 'global'}_${feed.last_error}`)
              }
              .width('100%')
              .borderRadius(14)
              .backgroundColor($r('app.color.surface_background'))
              .border({ width: 0.5, color: $r('app.color.card_border') })
            }
            .padding({ left: 12, right: 12 })
          }

          ListItem()
            .width('100%')
            .height(this.bottomDockPadding > 0 ? this.bottomDockPadding : this.controller.bottomAvoidVp + 16)
            .hitTestBehavior(HitTestMode.None)
        }
        .width('100%')
        .height('100%')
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
        void this.runRefreshAll();
      })

      HeaderGradientBlurOverlay({
        headerHeight: this.headerHeight(),
        active: this.scrolledDown,
        suppressed: this.refreshing || this.pullDownOffset > 2
      })

      RefreshProgressBar({
        controller: this.controller,
        topOffsetVp: this.headerHeight()
      })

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

      if (!this.useNativeTitleBar) {
        Column() {
          PageHeader({
            title: '订阅',
            subtitle: `${this.controller.feeds.length} 个订阅源 · ${this.controller.totalUnread} 篇未读`,
            titleSize: 20,
            showBack: false,
            hasTrailing: true,
            trailingBuilder: (): void => {
              this.trailingActionsBuilder();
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

      // Zero-size non-intercepting anchor so add-feed sheet covers HdsTabs cleanly
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.addSheetOpen, this.addFeedSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.addSheetOpen = false;
          }
        })

      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.manageSheetOpen, this.manageFolderTagSheetBuilder(), {
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.manageSheetOpen = false;
          }
        })
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.page_background'))
  }

  @Builder
  private manageFolderTagSheetBuilder() {
    FolderTagManageSheet({ controller: this.controller })
  }
}
