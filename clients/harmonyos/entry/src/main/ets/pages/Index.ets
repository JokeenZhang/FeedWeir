import { SymbolGlyphModifier, uiMaterial, window } from '@kit.ArkUI';
import {
  BottomBuilderParams,
  DividerMode,
  HdsBarLayoutMode,
  HdsBarStyle,
  HdsNavDestination,
  HdsNavDestinationTitleMode,
  HdsNavigation,
  HdsNavigationMenuItemOptions,
  HdsNavigationTitleBarOptions,
  HdsNavigationTitleMode,
  HdsSnackBar,
  HdsTabs,
  HdsTabsController,
  HdsTabsFloatingStyle,
  HdsTabsMiniBar,
  hdsMaterial,
  SnackBarIconType,
  SnackBarOperationType
} from '@kit.UIDesignKit';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { FolderTagManageSheet } from '../components/FolderTagManageSheet';
import { buildImmersiveTitleBarOptions, makeHdsMenuItem } from '../components/HdsTitleBarHelper';
import { PageHeader } from '../components/PageHeader';
import { Entry, ReadingListSource, ScopeFilter } from '../model/Types';
import { appController, AppController } from '../state/AppController';
import { appLogger } from '../utils/AppLogger';
import { ArticleReaderView } from '../views/ArticleReaderView';
import { AuthView } from '../views/AuthView';
import { EntryListView } from '../views/EntryListView';
import { FeedsTabView } from '../views/FeedsTabView';
import { ImageLightboxOverlay } from '../views/ImageLightboxOverlay';
import { PodcastBar, PodcastSheetContent } from '../views/PodcastBar';
import { SettingsView } from '../views/SettingsView';
import { SidebarView } from '../views/SidebarView';
import { SplashOverlay } from '../views/SplashOverlay';

const SPLASH_MIN_HOLD_MS = 550;

@Entry
@ComponentV2
struct Index {
  @Local controller: AppController = appController;
  private navStack: NavPathStack = new NavPathStack();
  private readonly hdsTabsController: HdsTabsController = new HdsTabsController();
  private readonly mainListScroller: Scroller = new Scroller();
  private readonly feedsScroller: Scroller = new Scroller();
  private readonly readLaterScroller: Scroller = new Scroller();
  private readonly settingsScroller: Scroller = new Scroller();
  private readonly scopeListScroller: Scroller = new Scroller();

  @Local private currentTabIndex: number = 0;
  @Local private miniBarStyle: HdsBarStyle = HdsBarStyle.COLLAPSE;
  @Local private showPodcastSheet: boolean = false;
  @Local private showSidebarDrawer: boolean = false;
  @Local private showSettingsModal: boolean = false;
  @Local private showSplash: boolean = true;
  @Local private mainSearchOpen: boolean = false;
  @Local private readLaterSearchOpen: boolean = false;
  @Local private scopeSearchOpen: boolean = false;
  @Local private addFeedSheetOpen: boolean = false;
  @Local private addFeedUrlInput: string = '';
  @Local private addingFeed: boolean = false;
  @Local private readerMoreSheetOpen: boolean = false;
  @Local private manageFolderTagSheetOpen: boolean = false;
  @Local private markReadSheetOpen: boolean = false;
  @Local private markReadTargetScope: ScopeFilter = { scope: 'unread', targetId: 0, label: '阅读' };
  @Local private markReadTargetTitle: string = '';
  @Local private markReadTargetCount: number = 0;

  private snackBar: HdsSnackBar | null = null;
  private splashMinElapsed: boolean = false;
  private splashTimerId: number = -1;

  aboutToAppear(): void {
    this.splashTimerId = setTimeout(() => {
      this.splashMinElapsed = true;
      this.tryDismissSplash();
    }, SPLASH_MIN_HOLD_MS);
  }

  aboutToDisappear(): void {
    if (this.splashTimerId >= 0) {
      clearTimeout(this.splashTimerId);
      this.splashTimerId = -1;
    }
  }

  @Monitor('controller.ready')
  onReadyChanged(): void {
    this.tryDismissSplash();
  }

  private tryDismissSplash(): void {
    if (this.showSplash && this.controller.ready && this.splashMinElapsed) {
      this.showSplash = false;
      appLogger.info('FeedWeirIndex', `splash dismissed hasUser=${Boolean(this.controller.user)} bp=${this.controller.breakpoint}`);
    }
  }

  @Monitor('controller.breakpoint')
  onBreakpointChanged(): void {
    if (this.controller.breakpoint !== 'sm') {
      this.showSidebarDrawer = false;
      if (this.navStack.size() > 0) {
        this.navStack.clear();
      }
    }
  }

  @Monitor('controller.openReaderSeq')
  onOpenReaderRequested(): void {
    if (this.controller.breakpoint === 'sm' && this.controller.selectedEntry) {
      const pathNames = this.navStack.getAllPathName();
      if (pathNames.length === 0 || pathNames[pathNames.length - 1] !== 'reader') {
        this.navStack.pushPathByName('reader', null);
      }
    }
  }

  private openEntry(entry: Entry, source: ReadingListSource = 'main'): void {
    void this.controller.openEntry(entry, source);
    if (this.controller.breakpoint === 'sm') {
      const pathNames = this.navStack.getAllPathName();
      if (pathNames.length === 0 || pathNames[pathNames.length - 1] !== 'reader') {
        this.navStack.pushPathByName('reader', null);
      }
    }
  }

  private openScopeList(next: ScopeFilter): void {
    void this.controller.setSubScopeFilter(next);
    if (this.controller.breakpoint === 'sm') {
      const pathNames = this.navStack.getAllPathName();
      if (pathNames.length > 0 && pathNames[pathNames.length - 1] === 'reader') {
        this.navStack.pop(false);
      }
      const nextNames = this.navStack.getAllPathName();
      if (nextNames.length === 0 || nextNames[nextNames.length - 1] !== 'scope_list') {
        this.navStack.pushPathByName('scope_list', null);
      }
    }
  }

  private jumpToFeedFromArticle(feedId: number): void {
    if (feedId <= 0) {
      return;
    }
    const feed = this.controller.feeds.find((f) => f.id === feedId);
    const label = feed ? (feed.title || feed.feed_url) : '所属订阅源';
    this.controller.jumpToFeed(feedId);
    if (this.controller.breakpoint === 'sm') {
      this.navStack.clear();
      this.currentTabIndex = 1;
      this.hdsTabsController.changeIndex(1);
      this.controller.showToast(`已定位到「${label}」`);
      return;
    }
    if (feed) {
      void this.controller.setScopeFilter({ scope: 'feed', targetId: feed.id, label });
    }
    if (this.controller.breakpoint === 'md') {
      this.showSidebarDrawer = true;
    }
    this.controller.showToast(`已定位到「${label}」`);
  }

  private openSettings(): void {
    this.showSidebarDrawer = false;
    if (this.controller.breakpoint === 'sm') {
      this.currentTabIndex = 3;
      this.hdsTabsController.changeIndex(3);
    } else {
      this.showSettingsModal = true;
    }
  }

  private phoneDockPadding(): number {
    return 92 + this.controller.bottomAvoidVp;
  }

  private buildSystemBarStyle(): window.SystemBarStyle {
    const colorStr: string = this.controller.isDarkMode ? '#F4F4F5' : '#0F172A';
    return { statusBarContentColor: colorStr };
  }

  private pillImmersiveMaterial(): uiMaterial.ImmersiveMaterial {
    return new uiMaterial.ImmersiveMaterial({
      style: uiMaterial.ImmersiveStyle.ULTRA_THIN,
      materialColor: Color.Transparent,
      colorInvert: true,
      applyShadow: true,
      interactive: true,
      lightEffect: {}
    });
  }

  private activeRootScroller(): Scroller {
    if (this.currentTabIndex === 1) {
      return this.feedsScroller;
    }
    if (this.currentTabIndex === 2) {
      return this.readLaterScroller;
    }
    if (this.currentTabIndex === 3) {
      return this.settingsScroller;
    }
    return this.mainListScroller;
  }

  private mainHeaderHeightVp(): number {
    return this.controller.topAvoidVp + 56 + (this.mainSearchOpen ? 98 : 48);
  }

  private readLaterHeaderHeightVp(): number {
    return this.controller.topAvoidVp + 56 + (this.readLaterSearchOpen ? 50 : 0);
  }

  private scopeHeaderHeightVp(): number {
    return this.controller.topAvoidVp + 56 + (this.scopeSearchOpen ? 50 : 0);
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

  private openMarkReadAction(scopeTarget: ScopeFilter, title: string, count: number): void {
    if (this.controller.capabilities.mark_read_published_before) {
      this.markReadTargetScope = scopeTarget;
      this.markReadTargetTitle = title;
      this.markReadTargetCount = count;
      this.markReadSheetOpen = true;
      return;
    }
    this.confirmMarkAllRead(scopeTarget, title, count);
  }

  private runPhoneMarkReadBeforeHours(hours: number): void {
    const scopeTarget = this.markReadTargetScope;
    const epoch = this.controller.currentSessionEpoch();
    const cutoffIso = new Date(Date.now() - hours * 3600 * 1000).toISOString();
    this.markReadSheetOpen = false;
    void this.controller.markScopeReadBefore(cutoffIso, scopeTarget).then((undoIds: number[]) => {
      this.showBatchUndoSnackBar(undoIds, epoch);
    });
  }

  private confirmMarkAllRead(scopeTarget: ScopeFilter, title: string, count: number): void {
    const epoch = this.controller.currentSessionEpoch();
    this.getUIContext().showAlertDialog({
      title: '确认全部标为已读？',
      message: `将把「${title}」下当前共 ${count} 篇范围文章在服务端标记为已读。`,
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

  private async submitFeedFromTitleBar(): Promise<void> {
    const clean = this.addFeedUrlInput.trim();
    if (!clean) {
      return;
    }
    this.addingFeed = true;
    try {
      await this.controller.subscribeFeedUrl(clean);
      this.addFeedUrlInput = '';
      this.addFeedSheetOpen = false;
    } catch (err) {
      this.controller.showToast((err as Error).message || '添加订阅失败');
    } finally {
      this.addingFeed = false;
    }
  }

  @Builder
  private readingFilterBottomBuilder() {
    Column({ space: 6 }) {
      Row({ space: 8 }) {
        if (this.controller.scope.scope === 'unread') {
          Button('未读')
            .type(ButtonType.Capsule)
            .fontSize(13)
            .height(40)
            .padding({ left: 16, right: 16 })
            .backgroundColor($r('app.color.text_main'))
            .fontColor($r('app.color.page_background'))
            .fontWeight(FontWeight.Medium)
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.controller.setScopeFilter({ scope: 'unread', targetId: 0, label: '阅读' });
            })
        } else {
          Button('未读')
            .type(ButtonType.Capsule)
            .fontSize(13)
            .height(40)
            .padding({ left: 16, right: 16 })
            .fontColor($r('sys.color.font_primary'))
            .systemMaterial(this.pillImmersiveMaterial())
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.controller.setScopeFilter({ scope: 'unread', targetId: 0, label: '阅读' });
            })
        }

        if (this.controller.scope.scope === 'all') {
          Button('全部文章')
            .type(ButtonType.Capsule)
            .fontSize(13)
            .height(40)
            .padding({ left: 16, right: 16 })
            .backgroundColor($r('app.color.text_main'))
            .fontColor($r('app.color.page_background'))
            .fontWeight(FontWeight.Medium)
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.controller.setScopeFilter({ scope: 'all', targetId: 0, label: '全部文章' });
            })
        } else {
          Button('全部文章')
            .type(ButtonType.Capsule)
            .fontSize(13)
            .height(40)
            .padding({ left: 16, right: 16 })
            .fontColor($r('sys.color.font_primary'))
            .systemMaterial(this.pillImmersiveMaterial())
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.controller.setScopeFilter({ scope: 'all', targetId: 0, label: '全部文章' });
            })
        }
      }
      .width('100%')
      .constraintSize({ minHeight: 40 })

      if (this.mainSearchOpen) {
        Search({ value: this.controller.searchQuery, placeholder: '搜索标题或摘要...' })
          .height(40)
          .fontColor($r('sys.color.font_primary'))
          .placeholderColor($r('sys.color.font_secondary'))
          .searchIcon({ color: $r('sys.color.icon_secondary') })
          .systemMaterial(this.pillImmersiveMaterial())
          .onChange((val: string) => {
            void this.controller.setSearch(val);
          })
      }
    }
    .width('100%')
    .padding({
      left: Math.max(16, this.controller.leftCutoutVp),
      right: Math.max(16, this.controller.rightCutoutVp),
      bottom: 4
    })
  }

  @Builder
  private readLaterSearchBottomBuilder() {
    Column() {
      Search({ value: this.controller.readLaterSearchQuery, placeholder: '搜索标题或摘要...' })
        .height(40)
        .fontColor($r('sys.color.font_primary'))
        .placeholderColor($r('sys.color.font_secondary'))
        .searchIcon({ color: $r('sys.color.icon_secondary') })
        .systemMaterial(this.pillImmersiveMaterial())
        .onChange((val: string) => {
          void this.controller.setReadLaterSearch(val);
        })
    }
    .width('100%')
    .padding({
      left: Math.max(16, this.controller.leftCutoutVp),
      right: Math.max(16, this.controller.rightCutoutVp),
      bottom: 6
    })
  }

  @Builder
  private scopeSearchBottomBuilder() {
    Column() {
      Search({ value: this.controller.subScopeSearchQuery, placeholder: '搜索标题或摘要...' })
        .height(40)
        .fontColor($r('sys.color.font_primary'))
        .placeholderColor($r('sys.color.font_secondary'))
        .searchIcon({ color: $r('sys.color.icon_secondary') })
        .systemMaterial(this.pillImmersiveMaterial())
        .onChange((val: string) => {
          void this.controller.setSubScopeSearch(val);
        })
    }
    .width('100%')
    .padding({
      left: Math.max(16, this.controller.leftCutoutVp),
      right: Math.max(16, this.controller.rightCutoutVp),
      bottom: 6
    })
  }

  private buildPhoneRootTitleBar(): HdsNavigationTitleBarOptions {
    if (this.currentTabIndex === 1) {
      const menu: Array<HdsNavigationMenuItemOptions> = [
        makeHdsMenuItem($r('sys.symbol.plus'), '添加订阅源', () => {
          this.addFeedSheetOpen = true;
        }),
        makeHdsMenuItem($r('sys.symbol.folder'), '管理文件夹与标签', () => {
          this.manageFolderTagSheetOpen = true;
        }),
        makeHdsMenuItem(
          $r('sys.symbol.arrow_clockwise'),
          '刷新全部订阅源',
          () => {
            void this.controller.refreshAllFeedsAndSync();
          },
          !this.controller.syncing && !this.controller.refreshRunning
        )
      ];
      return buildImmersiveTitleBarOptions(
        '订阅',
        `${this.controller.feeds.length} 个订阅源 · ${this.controller.totalUnread} 篇未读`,
        menu
      );
    }

    if (this.currentTabIndex === 2) {
      const menu: Array<HdsNavigationMenuItemOptions> = [
        makeHdsMenuItem($r('sys.symbol.magnifyingglass'), '搜索文章', () => {
          this.readLaterSearchOpen = !this.readLaterSearchOpen;
          if (!this.readLaterSearchOpen && this.controller.readLaterSearchQuery.length > 0) {
            void this.controller.setReadLaterSearch('');
          }
        })
      ];
      const sub = this.controller.readLaterListCount > 0 ? `${this.controller.readLaterListCount} 篇待读` : '暂无收藏文章';
      const bottom: BottomBuilderParams | undefined = this.readLaterSearchOpen
        ? {
            builder: (): void => {
              this.readLaterSearchBottomBuilder();
            },
            height: 50
          }
        : undefined;
      return buildImmersiveTitleBarOptions('稍后阅读', sub, menu, bottom);
    }

    if (this.currentTabIndex === 3) {
      return buildImmersiveTitleBarOptions('设置', '账号、同步与阅读偏好', []);
    }

    // Tab 0: 阅读
    const mainMenu: Array<HdsNavigationMenuItemOptions> = [
      makeHdsMenuItem($r('sys.symbol.magnifyingglass'), '搜索文章', () => {
        this.mainSearchOpen = !this.mainSearchOpen;
        if (!this.mainSearchOpen && this.controller.searchQuery.length > 0) {
          void this.controller.setSearch('');
        }
      })
    ];
    if (this.controller.entryCount > 0) {
      mainMenu.push(
        makeHdsMenuItem($r('sys.symbol.checkmark_circle'), '批量标已读', () => {
          this.openMarkReadAction(this.controller.scope, this.controller.scope.label, this.controller.entryCount);
        })
      );
    }
    const sub = this.controller.totalUnread > 0 ? `${this.controller.totalUnread} 篇未读` : '已全部读完';
    const filterBottom: BottomBuilderParams = {
      builder: (): void => {
        this.readingFilterBottomBuilder();
      },
      height: this.mainSearchOpen ? 98 : 48
    };
    return buildImmersiveTitleBarOptions(this.controller.scope.label, sub, mainMenu, filterBottom);
  }

  private buildScopeListTitleBar(): HdsNavigationTitleBarOptions {
    const menu: Array<HdsNavigationMenuItemOptions> = [
      makeHdsMenuItem($r('sys.symbol.magnifyingglass'), '搜索文章', () => {
        this.scopeSearchOpen = !this.scopeSearchOpen;
        if (!this.scopeSearchOpen && this.controller.subScopeSearchQuery.length > 0) {
          void this.controller.setSubScopeSearch('');
        }
      })
    ];
    if (this.controller.scopeEntryCount > 0) {
      menu.push(
        makeHdsMenuItem($r('sys.symbol.checkmark_circle'), '批量标已读', () => {
          this.openMarkReadAction(
            this.controller.subScope,
            this.controller.subScope.label,
            this.controller.scopeEntryCount
          );
        })
      );
    }
    const bottom: BottomBuilderParams | undefined = this.scopeSearchOpen
      ? {
          builder: (): void => {
            this.scopeSearchBottomBuilder();
          },
          height: 50
        }
      : undefined;
    return buildImmersiveTitleBarOptions(
      this.controller.subScope.label,
      `${this.controller.scopeEntryCount} 篇文章`,
      menu,
      bottom
    );
  }

  private buildReaderTitleBar(): HdsNavigationTitleBarOptions {
    const menu: Array<HdsNavigationMenuItemOptions> = [
      makeHdsMenuItem($r('sys.symbol.dot_grid_1x2'), '更多操作', () => {
        this.readerMoreSheetOpen = true;
      })
    ];
    return buildImmersiveTitleBarOptions(
      this.controller.selectedEntry?.feed_title || '正文阅读',
      '',
      menu
    );
  }

  @Builder
  private rootAddFeedSheetBuilder() {
    Column({ space: 16 }) {
      PageHeader({
        title: '添加新订阅',
        subtitle: '支持 RSS / Atom 地址或网站首页链接',
        titleSize: 18,
        showBack: false,
        hasTrailing: false
      })

      TextInput({ placeholder: 'https://example.com/feed.xml', text: this.addFeedUrlInput })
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
          this.addFeedUrlInput = val;
        })

      Button(this.addingFeed ? '正在解析并订阅...' : '确认订阅')
        .width('100%')
        .height(44)
        .fontSize(15)
        .fontWeight(FontWeight.Medium)
        .borderRadius(12)
        .backgroundColor($r('app.color.accent_primary'))
        .fontColor($r('app.color.on_accent_text'))
        .enabled(!this.addingFeed && this.addFeedUrlInput.trim().length > 0)
        .stateStyles({
          pressed: { .opacity(0.75) },
          disabled: { .opacity(0.45) },
          normal: { .opacity(1) }
        })
        .onClick(() => {
          void this.submitFeedFromTitleBar();
        })
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }

  @Builder
  private readerMoreSheetBuilder() {
    Scroll() {
      Column({ space: 10 }) {
        PageHeader({
          title: '文章操作',
          subtitle: this.controller.selectedEntry?.title || '',
          titleSize: 18,
          showBack: false,
          hasTrailing: false
        })

        if (this.controller.selectedEntry) {
          Button(this.controller.selectedEntry.is_read ? '标为未读' : '标为已读')
            .type(ButtonType.Normal)
            .width('100%')
            .height(44)
            .fontSize(14)
            .borderRadius(12)
            .backgroundColor($r('app.color.surface_background'))
            .fontColor($r('app.color.text_main'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.readerMoreSheetOpen = false;
              if (this.controller.selectedEntry) {
                void this.controller.toggleEntryRead(this.controller.selectedEntry);
              }
            })

          Button('重新提取网页全文')
            .type(ButtonType.Normal)
            .width('100%')
            .height(44)
            .fontSize(14)
            .borderRadius(12)
            .backgroundColor($r('app.color.surface_background'))
            .fontColor($r('app.color.text_main'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.readerMoreSheetOpen = false;
              void this.controller.fetchFulltextForSelected(true);
            })

          Button(this.controller.selectedEntry.is_media_pinned ? '取消永久离线归档' : '永久离线归档')
            .type(ButtonType.Normal)
            .width('100%')
            .height(44)
            .fontSize(14)
            .borderRadius(12)
            .backgroundColor(
              this.controller.selectedEntry.is_media_pinned
                ? $r('app.color.accent_soft_bg')
                : $r('app.color.surface_background')
            )
            .fontColor(
              this.controller.selectedEntry.is_media_pinned
                ? $r('app.color.accent_soft_text')
                : $r('app.color.text_main')
            )
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.readerMoreSheetOpen = false;
              if (this.controller.selectedEntry) {
                void this.controller.toggleEntryMediaPin(this.controller.selectedEntry);
              }
            })

          if (this.controller.capabilities.markdown_export) {
            Button('复制文章 Markdown')
              .type(ButtonType.Normal)
              .width('100%')
              .height(44)
              .fontSize(14)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .fontColor($r('app.color.text_main'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.readerMoreSheetOpen = false;
                if (this.controller.selectedEntry) {
                  void this.controller.copyEntryMarkdown(this.controller.selectedEntry.id, 'full');
                }
              })

            Button('复制划线笔记 Markdown')
              .type(ButtonType.Normal)
              .width('100%')
              .height(44)
              .fontSize(14)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .fontColor($r('app.color.text_main'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.readerMoreSheetOpen = false;
                if (this.controller.selectedEntry) {
                  void this.controller.copyEntryMarkdown(this.controller.selectedEntry.id, 'highlights');
                }
              })

            Button('系统分享 Markdown')
              .type(ButtonType.Normal)
              .width('100%')
              .height(44)
              .fontSize(14)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .fontColor($r('app.color.text_main'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.readerMoreSheetOpen = false;
                if (this.controller.selectedEntry) {
                  void this.controller.shareEntryMarkdown(this.controller.selectedEntry.id, 'full');
                }
              })
          }

          Button('定位所属订阅源')
            .type(ButtonType.Normal)
            .width('100%')
            .height(44)
            .fontSize(14)
            .borderRadius(12)
            .backgroundColor($r('app.color.surface_background'))
            .fontColor($r('app.color.text_main'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.readerMoreSheetOpen = false;
              if (this.controller.selectedEntry) {
                this.jumpToFeedFromArticle(this.controller.selectedEntry.feed_id);
              }
            })

          Button(this.controller.ttsController.isSpeaking ? '停止语音朗读' : '语音朗读正文')
            .type(ButtonType.Normal)
            .width('100%')
            .height(44)
            .fontSize(14)
            .borderRadius(12)
            .backgroundColor($r('app.color.surface_background'))
            .fontColor($r('app.color.text_main'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.readerMoreSheetOpen = false;
              const cur = this.controller.selectedEntry;
              if (cur) {
                if (this.controller.ttsController.isSpeaking) {
                  this.controller.ttsController.stop();
                } else {
                  const text = `${cur.title}。${cur.fulltext_html || cur.content_html || cur.summary}`;
                  void this.controller.ttsController.speak(cur.id, text).catch((err: Error) => {
                    this.controller.showToast(err.message || '语音朗读初始化失败');
                  });
                }
              }
            })

          if (this.isAudioEnclosure(this.controller.selectedEntry)) {
            Button('收听播客音频')
              .type(ButtonType.Normal)
              .width('100%')
              .height(44)
              .fontSize(14)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .fontColor($r('app.color.text_main'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.readerMoreSheetOpen = false;
                if (this.controller.selectedEntry) {
                  void this.controller.playPodcastForEntry(this.controller.selectedEntry);
                  this.showPodcastSheet = true;
                }
              })
          }

          if (this.controller.selectedEntry.url) {
            Button('系统浏览器打开原文')
              .type(ButtonType.Normal)
              .width('100%')
              .height(44)
              .fontSize(14)
              .borderRadius(12)
              .backgroundColor($r('app.color.surface_background'))
              .fontColor($r('app.color.accent_soft_text'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.readerMoreSheetOpen = false;
                if (this.controller.selectedEntry) {
                  this.controller.openExternalUrl(this.controller.selectedEntry.url);
                }
              })
          }
        }
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
    }
    .width('100%')
    .constraintSize({ maxHeight: 460 })
    .scrollBar(BarState.Off)
  }

  @Builder
  private podcastMiniBarBuilder() {
    if (this.miniBarStyle === HdsBarStyle.EXPAND && this.controller.podcastPlayer.activeTrack) {
      Row({ space: 8 }) {
        Row({ space: 6 }) {
          SymbolGlyph($r('sys.symbol.headphones'))
            .fontSize(17)
            .fontColor([$r('app.color.accent_soft_text')])
          Text(this.controller.podcastPlayer.activeTrack.title)
            .fontSize(12)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_main'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
        }
        .layoutWeight(1)
        .height(44)
        .onClick(() => {
          this.showPodcastSheet = true;
        })

        CircleIconButton({
          symbol: this.controller.podcastPlayer.isPlaying
            ? $r('sys.symbol.pause_fill')
            : $r('sys.symbol.play_fill'),
          iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
          bgColor: $r('app.color.accent_primary'),
          iconColor: $r('app.color.on_accent_text'),
          label: this.controller.podcastPlayer.isPlaying ? '暂停播客' : '播放播客',
          onTap: () => {
            void this.controller.podcastPlayer.togglePlay();
          }
        })
      }
      .height(56)
      .padding({ left: 12, right: 8 })
    } else {
      Stack({ alignContent: Alignment.Center }) {
        SymbolGlyph($r('sys.symbol.headphones'))
          .fontSize(20)
          .fontColor([$r('app.color.accent_soft_text')])
      }
      .width(52)
      .height(52)
      .onClick(() => {
        this.showPodcastSheet = true;
      })
    }
  }

  private buildHdsTabsFloatingStyle(): HdsTabsFloatingStyle {
    const miniBar: HdsTabsMiniBar | undefined = this.controller.podcastPlayer.activeTrack
      ? {
          miniBarBuilder: (): void => {
            this.podcastMiniBarBuilder();
          },
          miniBarStyle: this.miniBarStyle,
          enableMiniBarBackground: true,
          enableMiniBarClip: true,
          barLayoutMode: HdsBarLayoutMode.HORIZONTAL,
          onBarStyleChange: (nextStyle: HdsBarStyle) => {
            this.miniBarStyle = nextStyle;
          }
        }
      : undefined;

    return {
      barSideMargin: 14,
      barBottomMargin: Math.max(8, this.controller.bottomAvoidVp),
      gradientMask: { maskColor: $r('app.color.page_background') },
      systemMaterialEffect: {
        materialType: hdsMaterial.MaterialType.IMMERSIVE,
        materialLevel: hdsMaterial.MaterialLevel.EXQUISITE
      },
      miniBar
    };
  }

  @Builder
  navDestBuilder(name: string, _param?: Object) {
    if (name === 'reader') {
      HdsNavDestination() {
        Column() {
          ArticleReaderView({
            controller: this.controller,
            showBack: true,
            useNativeTitleBar: true,
            nativeHeaderHeightVp: this.controller.topAvoidVp + 56,
            onBack: () => {
              this.navStack.pop();
            },
            onOpenPodcastSheet: () => {
              this.showPodcastSheet = true;
            },
            onJumpToFeed: (feedId: number) => {
              this.jumpToFeedFromArticle(feedId);
            }
          })
        }
        .width('100%')
        .height('100%')
        .ignoreLayoutSafeArea([LayoutSafeAreaType.SYSTEM], [LayoutSafeAreaEdge.TOP])
      }
      .titleMode(HdsNavDestinationTitleMode.MINI)
      .titleBar(this.buildReaderTitleBar())
      .systemBarStyle(this.buildSystemBarStyle(), this.buildSystemBarStyle())
      .backgroundColor($r('app.color.page_background'))
    } else if (name === 'scope_list') {
      HdsNavDestination() {
        Column() {
          EntryListView({
            controller: this.controller,
            mode: 'scope',
            showBack: true,
            useNativeTitleBar: true,
            nativeHeaderHeightVp: this.scopeHeaderHeightVp(),
            externalScroller: this.scopeListScroller,
            bottomDockPadding: this.controller.bottomAvoidVp + 16,
            onBack: () => {
              this.scopeSearchOpen = false;
              this.controller.clearSubScope();
              this.navStack.pop();
            },
            onOpenEntry: (entry: Entry, source: ReadingListSource) => {
              this.openEntry(entry, source);
            },
            onOpenSettings: () => {
              this.openSettings();
            }
          })
        }
        .width('100%')
        .height('100%')
        .ignoreLayoutSafeArea([LayoutSafeAreaType.SYSTEM], [LayoutSafeAreaEdge.TOP])
      }
      .titleMode(HdsNavDestinationTitleMode.MINI)
      .titleBar(this.buildScopeListTitleBar())
      .bindToScrollable([this.scopeListScroller])
      .systemBarStyle(this.buildSystemBarStyle(), this.buildSystemBarStyle())
      .backgroundColor($r('app.color.page_background'))
      .onDisAppear(() => {
        this.scopeSearchOpen = false;
        this.controller.clearSubScope();
      })
    } else if (name === 'settings') {
      HdsNavDestination() {
        Column() {
          SettingsView({
            controller: this.controller,
            showBack: true,
            useNativeTitleBar: true,
            nativeHeaderHeightVp: this.controller.topAvoidVp + 56,
            onClose: () => {
              this.navStack.pop();
            }
          })
        }
        .width('100%')
        .height('100%')
        .ignoreLayoutSafeArea([LayoutSafeAreaType.SYSTEM], [LayoutSafeAreaEdge.TOP])
      }
      .titleMode(HdsNavDestinationTitleMode.MINI)
      .titleBar(buildImmersiveTitleBarOptions('设置', '账号、同步与阅读偏好', []))
      .systemBarStyle(this.buildSystemBarStyle(), this.buildSystemBarStyle())
      .backgroundColor($r('app.color.page_background'))
    }
  }

  @Builder
  private podcastSheetBuilder() {
    PodcastSheetContent({
      controller: this.controller,
      onClose: () => {
        this.showPodcastSheet = false;
      }
    })
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column() {
        if (!this.controller.ready) {
          Column({ space: 12 }) {
            LoadingProgress().width(36).height(36)
            Text('正在加载讯堰 FeedWeir...')
              .fontSize(14)
              .fontColor($r('app.color.text_muted'))
          }
          .width('100%')
          .height('100%')
          .justifyContent(FlexAlign.Center)
          .backgroundColor($r('app.color.start_window_background'))
        } else if (!this.controller.user) {
          AuthView({ controller: this.controller })
        } else {
          Column() {
            if (this.controller.breakpoint === 'lg') {
              // 3-column tablet/desktop layout
              SideBarContainer(SideBarContainerType.Embed) {
                SidebarView({
                  controller: this.controller,
                  onScopeSelected: () => {},
                  onOpenSettings: () => this.openSettings()
                })

                Row() {
                  Column() {
                    EntryListView({
                      controller: this.controller,
                      mode: 'main',
                      showMenuButton: false,
                      onOpenSidebar: () => {},
                      onOpenEntry: (entry: Entry, source: ReadingListSource) => this.openEntry(entry, source),
                      onOpenSettings: () => this.openSettings()
                    })
                  }
                  .width(350)
                  .height('100%')
                  .border({ width: { right: 0.5 }, color: $r('app.color.divider') })

                  Column() {
                    ArticleReaderView({
                      controller: this.controller,
                      showBack: false,
                      onBack: () => {},
                      onOpenPodcastSheet: () => {
                        this.showPodcastSheet = true;
                      },
                      onJumpToFeed: (feedId: number) => {
                        this.jumpToFeedFromArticle(feedId);
                      }
                    })
                  }
                  .layoutWeight(1)
                  .height('100%')
                }
                .width('100%')
                .height('100%')
              }
              .sideBarWidth(256)
              .minSideBarWidth(220)
              .maxSideBarWidth(300)
              .showControlButton(false)
              .layoutWeight(1)
              .width('100%')
            } else if (this.controller.breakpoint === 'md') {
              // 2-column foldable split layout + overlay drawer with scrim
              SideBarContainer(SideBarContainerType.Overlay) {
                SidebarView({
                  controller: this.controller,
                  onScopeSelected: () => {
                    this.showSidebarDrawer = false;
                  },
                  onOpenSettings: () => this.openSettings()
                })

                Stack() {
                  Row() {
                    Column() {
                      EntryListView({
                        controller: this.controller,
                        mode: 'main',
                        showMenuButton: true,
                        onOpenSidebar: () => {
                          this.showSidebarDrawer = !this.showSidebarDrawer;
                        },
                        onOpenEntry: (entry: Entry, source: ReadingListSource) => this.openEntry(entry, source),
                        onOpenSettings: () => this.openSettings()
                      })
                    }
                    .width('42%')
                    .height('100%')
                    .border({ width: { right: 0.5 }, color: $r('app.color.divider') })

                    Column() {
                      ArticleReaderView({
                        controller: this.controller,
                        showBack: false,
                        onBack: () => {},
                        onOpenPodcastSheet: () => {
                          this.showPodcastSheet = true;
                        },
                        onJumpToFeed: (feedId: number) => {
                          this.jumpToFeedFromArticle(feedId);
                        }
                      })
                    }
                    .layoutWeight(1)
                    .height('100%')
                  }
                  .width('100%')
                  .height('100%')

                  if (this.showSidebarDrawer) {
                    Column()
                      .width('100%')
                      .height('100%')
                      .backgroundColor($r('app.color.overlay_scrim'))
                      .onClick(() => {
                        this.showSidebarDrawer = false;
                      })
                  }
                }
                .width('100%')
                .height('100%')
              }
              .showSideBar(this.showSidebarDrawer)
              .sideBarWidth(264)
              .showControlButton(false)
              .onChange((isShow: boolean) => {
                this.showSidebarDrawer = isShow;
              })
              .layoutWeight(1)
              .width('100%')
            } else {
              // Phone ('sm') native HdsNavigation + Immersive titleBar + floating liquid-glass HdsTabs + HdsTabsMiniBar
              HdsNavigation(this.navStack) {
                HdsTabs({
                  barPosition: BarPosition.End,
                  index: this.currentTabIndex,
                  controller: this.hdsTabsController
                }) {
                  TabContent() {
                    EntryListView({
                      controller: this.controller,
                      mode: 'main',
                      useNativeTitleBar: true,
                      nativeHeaderHeightVp: this.mainHeaderHeightVp(),
                      externalScroller: this.mainListScroller,
                      bottomDockPadding: this.phoneDockPadding(),
                      onOpenEntry: (entry: Entry, source: ReadingListSource) => this.openEntry(entry, source),
                      onOpenSettings: () => this.openSettings()
                    })
                  }
                  .tabBar(
                    BottomTabBarStyle.of(
                      {
                        normal: new SymbolGlyphModifier($r('sys.symbol.doc_text')).fontColor([$r('sys.color.icon_secondary')]),
                        selected: new SymbolGlyphModifier($r('sys.symbol.doc_text_fill')).fontColor([$r('app.color.accent_soft_text')])
                      },
                      '阅读'
                    )
                      .labelStyle({
                        unselectedColor: $r('sys.color.font_secondary'),
                        selectedColor: $r('app.color.accent_soft_text')
                      })
                  )

                  TabContent() {
                    FeedsTabView({
                      controller: this.controller,
                      useNativeTitleBar: true,
                      nativeHeaderHeightVp: this.controller.topAvoidVp + 56,
                      externalScroller: this.feedsScroller,
                      bottomDockPadding: this.phoneDockPadding(),
                      onOpenScope: (next: ScopeFilter) => {
                        this.openScopeList(next);
                      }
                    })
                  }
                  .tabBar(
                    BottomTabBarStyle.of(
                      {
                        normal: new SymbolGlyphModifier($r('sys.symbol.folder')).fontColor([$r('sys.color.icon_secondary')]),
                        selected: new SymbolGlyphModifier($r('sys.symbol.folder_fill')).fontColor([$r('app.color.accent_soft_text')])
                      },
                      '订阅'
                    )
                      .labelStyle({
                        unselectedColor: $r('sys.color.font_secondary'),
                        selectedColor: $r('app.color.accent_soft_text')
                      })
                  )

                  TabContent() {
                    EntryListView({
                      controller: this.controller,
                      mode: 'readlater',
                      useNativeTitleBar: true,
                      nativeHeaderHeightVp: this.readLaterHeaderHeightVp(),
                      externalScroller: this.readLaterScroller,
                      bottomDockPadding: this.phoneDockPadding(),
                      onOpenEntry: (entry: Entry, source: ReadingListSource) => this.openEntry(entry, source),
                      onOpenSettings: () => this.openSettings()
                    })
                  }
                  .tabBar(
                    BottomTabBarStyle.of(
                      {
                        normal: new SymbolGlyphModifier($r('sys.symbol.bookmark')).fontColor([$r('sys.color.icon_secondary')]),
                        selected: new SymbolGlyphModifier($r('sys.symbol.bookmark_fill')).fontColor([$r('app.color.accent_soft_text')])
                      },
                      '稍后'
                    )
                      .labelStyle({
                        unselectedColor: $r('sys.color.font_secondary'),
                        selectedColor: $r('app.color.accent_soft_text')
                      })
                  )

                  TabContent() {
                    SettingsView({
                      controller: this.controller,
                      showBack: false,
                      useNativeTitleBar: true,
                      nativeHeaderHeightVp: this.controller.topAvoidVp + 56,
                      externalScroller: this.settingsScroller,
                      bottomDockPadding: this.phoneDockPadding(),
                      onClose: () => {}
                    })
                  }
                  .tabBar(
                    BottomTabBarStyle.of(
                      {
                        normal: new SymbolGlyphModifier($r('sys.symbol.gearshape')).fontColor([$r('sys.color.icon_secondary')]),
                        selected: new SymbolGlyphModifier($r('sys.symbol.gearshape_fill')).fontColor([$r('app.color.accent_soft_text')])
                      },
                      '设置'
                    )
                      .labelStyle({
                        unselectedColor: $r('sys.color.font_secondary'),
                        selectedColor: $r('app.color.accent_soft_text')
                      })
                  )
                }
                .barOverlap(true)
                .divider({ mode: DividerMode.NONE })
                .barFloatingStyle(this.buildHdsTabsFloatingStyle())
                .scrollable(false)
                .width('100%')
                .height('100%')
                .ignoreLayoutSafeArea([LayoutSafeAreaType.SYSTEM], [LayoutSafeAreaEdge.TOP])
                .onChange((idx: number) => {
                  this.currentTabIndex = idx;
                })
              }
              .mode(NavigationMode.Stack)
              .titleMode(HdsNavigationTitleMode.MINI)
              .hideBackButton(true)
              .titleBar(this.buildPhoneRootTitleBar())
              .bindToScrollable([this.activeRootScroller()])
              .hideToolBar(true)
              .systemBarStyle(this.buildSystemBarStyle(), this.buildSystemBarStyle())
              .navDestination(this.navDestBuilder)
              .layoutWeight(1)
              .width('100%')
            }

            if (this.controller.breakpoint !== 'sm') {
              PodcastBar({
                controller: this.controller,
                onOpenSheet: () => {
                  this.showPodcastSheet = true;
                }
              })
            }
          }
          .width('100%')
          .height('100%')
        }
      }
      .width('100%')
      .height('100%')

      if (this.showSettingsModal) {
        SettingsView({
          controller: this.controller,
          showBack: true,
          onClose: () => {
            this.showSettingsModal = false;
          }
        })
      }

      if (this.controller.locateFallback && this.controller.user) {
        Column({ space: 10 }) {
          Text(this.controller.locateFallback.status === 'matched_feed_only'
            ? '已订阅该源，但库内暂无此文'
            : '未在你的订阅库找到此内容')
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_main'))
          Text(this.controller.locateFallbackTitle)
            .fontSize(12)
            .fontColor($r('app.color.text_secondary'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Row({ space: 8 }) {
            Button('关闭')
              .layoutWeight(1)
              .height(38)
              .backgroundColor($r('app.color.surface_subtle'))
              .fontColor($r('app.color.text_secondary'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.controller.dismissLocateFallback();
              })
            if (this.controller.locateFallback.status === 'matched_feed_only' && this.controller.locateFallback.feed) {
              Button(this.controller.locateFallbackBusy ? '刷新中…' : '刷新并重查')
                .layoutWeight(1)
                .height(38)
                .backgroundColor($r('app.color.accent_primary'))
                .fontColor($r('app.color.on_accent_text'))
                .enabled(!this.controller.locateFallbackBusy)
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  disabled: { .opacity(0.45) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.refreshFallbackFeed();
                })
            } else if (this.controller.locateFallback.feed_url) {
              Button(this.controller.locateFallbackBusy ? '订阅中…' : '一键订阅')
                .layoutWeight(1)
                .height(38)
                .backgroundColor($r('app.color.accent_primary'))
                .fontColor($r('app.color.on_accent_text'))
                .enabled(!this.controller.locateFallbackBusy)
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  disabled: { .opacity(0.45) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.subscribeFallbackFeed();
                })
            }
          }
          .width('100%')
          if (this.controller.locateFallback.article_url) {
            Row({ space: 8 }) {
              Button('剪藏到稍后阅读')
                .layoutWeight(1)
                .height(36)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_main'))
                .enabled(!this.controller.locateFallbackBusy)
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  disabled: { .opacity(0.45) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.clipFallbackArticle();
                })
              Button('浏览器打开')
                .layoutWeight(1)
                .height(36)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_main'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  const target = this.controller.locateFallback?.article_url ?? '';
                  this.controller.dismissLocateFallback();
                  if (target) {
                    this.controller.openExternalUrl(target);
                  }
                })
            }
            .width('100%')
          }
        }
        .padding(16)
        .margin({ left: 16, right: 16, bottom: this.controller.bottomAvoidVp + 96 })
        .borderRadius(16)
        .backgroundColor($r('app.color.surface_background'))
        .shadow({ radius: 18, color: $r('app.color.capsule_shadow') })
      } else if (this.controller.handoffPrompt && this.controller.user) {
        Column({ space: 8 }) {
          Text(`来自「${this.controller.handoffPrompt.deviceLabel}」的阅读接续`)
            .fontSize(14)
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_main'))
          Text(
            `《${this.controller.handoffPrompt.entryTitle}》` +
            (this.controller.handoffPrompt.scrollRatio > 0
              ? ` · 已读 ${Math.round(this.controller.handoffPrompt.scrollRatio * 100)}%`
              : '')
          )
            .fontSize(12)
            .fontColor($r('app.color.text_secondary'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Row({ space: 10 }) {
            Button('忽略')
              .layoutWeight(1)
              .height(38)
              .backgroundColor($r('app.color.surface_subtle'))
              .fontColor($r('app.color.text_secondary'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.controller.dismissHandoffPrompt();
              })
            Button('继续阅读')
              .layoutWeight(1)
              .height(38)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                void this.controller.acceptHandoffPrompt();
              })
          }
          .width('100%')
        }
        .padding(16)
        .margin({ left: 16, right: 16, bottom: this.controller.bottomAvoidVp + 96 })
        .borderRadius(16)
        .backgroundColor($r('app.color.surface_background'))
        .shadow({ radius: 18, color: $r('app.color.capsule_shadow') })
      } else if (this.controller.pendingShareUrl && this.controller.user) {
        Column({ space: 10 }) {
          Text('收到分享订阅链接')
            .fontSize(15)
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_main'))
          Text(this.controller.pendingShareUrl)
            .fontSize(12)
            .fontColor($r('app.color.text_secondary'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Row({ space: 10 }) {
            Button('忽略')
              .layoutWeight(1)
              .height(40)
              .backgroundColor($r('app.color.surface_subtle'))
              .fontColor($r('app.color.text_secondary'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                this.controller.clearPendingShareUrl();
              })
            Button('一键订阅')
              .layoutWeight(1)
              .height(40)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                const u = this.controller.pendingShareUrl;
                this.controller.clearPendingShareUrl();
                void this.controller.subscribeFeedUrl(u).catch((err: Error) => {
                  this.controller.showToast(err.message || '订阅失败');
                });
              })
          }
          .width('100%')
        }
        .padding(16)
        .margin({ left: 16, right: 16, bottom: this.controller.bottomAvoidVp + 96 })
        .borderRadius(16)
        .backgroundColor($r('app.color.surface_background'))
        .shadow({ radius: 18, color: $r('app.color.capsule_shadow') })
      }

      if (this.controller.toastMessage) {
        Text(this.controller.toastMessage)
          .fontSize(13)
          .fontColor($r('app.color.on_accent_text'))
          .backgroundColor($r('app.color.toast_bg'))
          .padding({ left: 16, right: 16, top: 9, bottom: 9 })
          .borderRadius(18)
          .margin({ bottom: this.controller.bottomAvoidVp + 98 })
      }

      // Zero-size non-intercepting anchor for PodcastSheetContent
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.showPodcastSheet, this.podcastSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.showPodcastSheet = false;
          }
        })

      // Zero-size non-intercepting anchor for Add-Feed sheet from native HdsNavigation titleBar
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.addFeedSheetOpen, this.rootAddFeedSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.addFeedSheetOpen = false;
          }
        })

      // Zero-size non-intercepting anchor for Reader more-actions sheet
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.readerMoreSheetOpen, this.readerMoreSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.readerMoreSheetOpen = false;
          }
        })

      // Zero-size non-intercepting anchor for Folder/Tag management sheet from phone Feeds tab
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.manageFolderTagSheetOpen, this.phoneManageFolderTagSheetBuilder(), {
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.manageFolderTagSheetOpen = false;
          }
        })

      // Zero-size non-intercepting anchor for batch Mark-Read options sheet on phone
      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.markReadSheetOpen, this.markReadOptionsSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.markReadSheetOpen = false;
          }
        })

      ImageLightboxOverlay({ controller: this.controller })

      if (this.showSplash) {
        SplashOverlay()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.start_window_background'))
  }

  @Builder
  private phoneManageFolderTagSheetBuilder() {
    FolderTagManageSheet({ controller: this.controller })
  }

  @Builder
  private markReadOptionsSheetBuilder() {
    Column({ space: 10 }) {
      PageHeader({
        title: '批量标为已读',
        subtitle: `范围：「${this.markReadTargetTitle}」`,
        titleSize: 18,
        showBack: false,
        hasTrailing: false
      })

      Button('24 小时前标为已读')
        .type(ButtonType.Normal)
        .width('100%')
        .height(44)
        .fontSize(14)
        .borderRadius(12)
        .backgroundColor($r('app.color.surface_background'))
        .fontColor($r('app.color.text_main'))
        .stateStyles({
          pressed: { .opacity(0.75) },
          normal: { .opacity(1) }
        })
        .onClick(() => {
          this.runPhoneMarkReadBeforeHours(24);
        })

      Button('7 天前标为已读')
        .type(ButtonType.Normal)
        .width('100%')
        .height(44)
        .fontSize(14)
        .borderRadius(12)
        .backgroundColor($r('app.color.surface_background'))
        .fontColor($r('app.color.text_main'))
        .stateStyles({
          pressed: { .opacity(0.75) },
          normal: { .opacity(1) }
        })
        .onClick(() => {
          this.runPhoneMarkReadBeforeHours(24 * 7);
        })

      Button('全部标为已读')
        .type(ButtonType.Normal)
        .width('100%')
        .height(44)
        .fontSize(14)
        .borderRadius(12)
        .backgroundColor($r('app.color.danger_soft_bg'))
        .fontColor($r('app.color.danger_text'))
        .stateStyles({
          pressed: { .opacity(0.75) },
          normal: { .opacity(1) }
        })
        .onClick(() => {
          this.markReadSheetOpen = false;
          this.confirmMarkAllRead(this.markReadTargetScope, this.markReadTargetTitle, this.markReadTargetCount);
        })
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }
}
