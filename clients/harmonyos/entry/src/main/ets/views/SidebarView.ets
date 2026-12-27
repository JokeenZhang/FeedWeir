import { CachedRemoteImage } from '../components/CachedRemoteImage';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { FolderTagManageSheet } from '../components/FolderTagManageSheet';
import { PageHeader } from '../components/PageHeader';
import { RefreshProgressBar } from '../components/RefreshProgressBar';
import { Feed, FeedDefaultView, FeedMarginNotesMode, Folder, ScopeFilter, ScopeType, Tag } from '../model/Types';
import { AppController } from '../state/AppController';

type SidebarNodeKind = 'header' | 'folder' | 'feed' | 'tag';

interface SidebarNode {
  key: string;
  kind: SidebarNodeKind;
  title: string;
  folder?: Folder;
  feed?: Feed;
  tag?: Tag;
  indented: boolean;
}

@ComponentV2
export struct SidebarView {
  @Param @Require controller: AppController;
  @Event onScopeSelected: () => void = () => {};
  @Event onOpenSettings: () => void = () => {};

  @Local private showAddSheet: boolean = false;
  @Local private showManageSheet: boolean = false;
  @Local private feedUrlInput: string = '';
  @Local private addingFeed: boolean = false;

  private readonly sidebarScroller: Scroller = new Scroller();

  aboutToAppear(): void {
    if (this.controller.highlightFeedId > 0) {
      this.onScrollToFeed();
    }
  }

  @Monitor('controller.scrollToFeedSeq')
  onScrollToFeed(): void {
    const targetId = this.controller.highlightFeedId;
    if (targetId <= 0) {
      return;
    }
    const nodes = this.buildSidebarNodes();
    const nodeIdx = nodes.findIndex((n) => n.kind === 'feed' && n.feed?.id === targetId);
    if (nodeIdx >= 0) {
      setTimeout(() => {
        try {
          // ListItem index = 1 (smart rows group) + nodeIdx
          this.sidebarScroller.scrollToIndex(1 + nodeIdx, true, ScrollAlign.CENTER);
        } catch {
          // ignore if sidebar list not attached
        }
      }, 60);
    }
  }

  private isFolderCollapsed(folderId: number): boolean {
    return this.controller.collapsedFolderIds.indexOf(folderId) >= 0;
  }

  private feedsInFolder(folderId: number | null): Feed[] {
    return this.controller.feeds.filter((f) => (f.folder_id ?? null) === folderId);
  }

  private folderUnreadCount(folderId: number): number {
    let total = 0;
    const list = this.feedsInFolder(folderId);
    for (let i = 0; i < list.length; i++) {
      total += list[i].unread_count;
    }
    return total;
  }

  private buildSidebarNodes(): SidebarNode[] {
    const nodes: SidebarNode[] = [];
    if (this.controller.folders.length > 0) {
      nodes.push({
        key: 'hdr_folders',
        kind: 'header',
        title: '文件夹',
        indented: false
      });
      for (let i = 0; i < this.controller.folders.length; i++) {
        const fld = this.controller.folders[i];
        const collapsed = this.isFolderCollapsed(fld.id);
        nodes.push({
          key: `fld_${fld.id}_${collapsed ? 'c' : 'e'}_${this.folderUnreadCount(fld.id)}`,
          kind: 'folder',
          title: fld.name,
          folder: fld,
          indented: false
        });
        if (!collapsed) {
          const childFeeds = this.feedsInFolder(fld.id);
          for (let j = 0; j < childFeeds.length; j++) {
            const feed = childFeeds[j];
            nodes.push({
              key: `feed_${feed.id}_${feed.unread_count}_${feed.is_pinned ? 1 : 0}_${feed.default_view}_${feed.margin_notes_mode ?? 'global'}`,
              kind: 'feed',
              title: feed.title || feed.feed_url,
              feed,
              indented: true
            });
          }
        }
      }
    }

    const ungrouped = this.feedsInFolder(null);
    if (ungrouped.length > 0 || this.controller.folders.length === 0) {
      nodes.push({
        key: 'hdr_ungrouped',
        kind: 'header',
        title: this.controller.folders.length > 0 ? '未分类订阅源' : '订阅源',
        indented: false
      });
      for (let i = 0; i < ungrouped.length; i++) {
        const feed = ungrouped[i];
        nodes.push({
          key: `feed_${feed.id}_${feed.unread_count}_${feed.is_pinned ? 1 : 0}_${feed.default_view}_${feed.margin_notes_mode ?? 'global'}`,
          kind: 'feed',
          title: feed.title || feed.feed_url,
          feed,
          indented: false
        });
      }
    }

    if (this.controller.tags.length > 0) {
      nodes.push({
        key: 'hdr_tags',
        kind: 'header',
        title: '标签',
        indented: false
      });
      for (let i = 0; i < this.controller.tags.length; i++) {
        const tag = this.controller.tags[i];
        nodes.push({
          key: `tag_${tag.id}`,
          kind: 'tag',
          title: `# ${tag.name}`,
          tag,
          indented: false
        });
      }
    }
    return nodes;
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

  private selectScope(next: ScopeFilter): void {
    void this.controller.setScopeFilter(next);
    this.onScopeSelected();
  }

  private async submitFeed(): Promise<void> {
    const u = this.feedUrlInput.trim();
    if (!u) {
      return;
    }
    this.addingFeed = true;
    try {
      await this.controller.subscribeFeedUrl(u);
      this.feedUrlInput = '';
      this.showAddSheet = false;
    } catch (err) {
      this.controller.showToast((err as Error).message || '添加订阅失败');
    } finally {
      this.addingFeed = false;
    }
  }

  @Builder
  private addFeedSheetBuilder() {
    Column({ space: 14 }) {
      PageHeader({
        title: '添加新订阅',
        subtitle: '支持 RSS / Atom 或网站地址',
        titleSize: 18
      })

      TextInput({ placeholder: '输入 RSS / Atom / 网站 URL', text: this.feedUrlInput })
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

      Button(this.addingFeed ? '正在订阅...' : '确认订阅')
        .width('100%')
        .height(44)
        .fontSize(14)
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

  @Builder
  private smartRow(label: string, scopeType: ScopeType, count: number) {
    Row() {
      Text(label)
        .fontSize(14)
        .fontWeight(this.controller.scope.scope === scopeType ? FontWeight.Bold : FontWeight.Normal)
        .fontColor(
          this.controller.scope.scope === scopeType
            ? $r('app.color.accent_soft_text')
            : $r('app.color.text_main')
        )
      Blank()
      if (count > 0) {
        Text(String(count))
          .fontSize(12)
          .fontColor($r('app.color.text_muted'))
      }
    }
    .width('100%')
    .constraintSize({ minHeight: 42 })
    .padding({ left: 12, right: 12, top: 9, bottom: 9 })
    .borderRadius(10)
    .backgroundColor(
      this.controller.scope.scope === scopeType ? $r('app.color.accent_soft_bg') : Color.Transparent
    )
    .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
    .onClick(() => {
      this.selectScope({ scope: scopeType, targetId: 0, label });
    })
  }

  build() {
    Stack() {
      Column() {
        Row({ space: 6 }) {
          Column({ space: 2 }) {
            Text('讯堰 FeedWeir')
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.controller.user?.username ?? '')
              .fontSize(11)
              .fontColor($r('app.color.text_muted'))
          }
          .alignItems(HorizontalAlign.Start)
          .layoutWeight(1)

          CircleIconButton({
            symbol: $r('sys.symbol.plus'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.accent_soft_bg'),
            iconColor: $r('app.color.accent_soft_text'),
            label: '添加订阅源',
            onTap: () => {
              this.showAddSheet = true;
            }
          })

          CircleIconButton({
            symbol: $r('sys.symbol.folder'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            label: '管理文件夹与标签',
            onTap: () => {
              this.showManageSheet = true;
            }
          })

          CircleIconButton({
            symbol: $r('sys.symbol.arrow_clockwise'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            enabledBtn: !this.controller.syncing && !this.controller.refreshRunning,
            label: '刷新全部订阅源',
            onTap: () => {
              void this.controller.refreshAllFeedsAndSync();
            }
          })

          CircleIconButton({
            symbol: $r('sys.symbol.gearshape'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            label: '设置',
            onTap: () => {
              this.onOpenSettings();
            }
          })
        }
        .width('100%')
        .padding({
          left: Math.max(12, this.controller.leftCutoutVp),
          right: 12,
          top: this.controller.topAvoidVp + 6,
          bottom: 8
        })

        if (this.controller.refreshTarget === 'sidebar') {
          RefreshProgressBar({
            controller: this.controller,
            topOffsetVp: 0
          })
        }

        List({ space: 2, scroller: this.sidebarScroller }) {
          ListItem() {
            Column({ space: 2 }) {
              this.smartRow('全部文章', 'all', this.controller.totalEntries)
              this.smartRow('阅读', 'unread', this.controller.totalUnread)
              this.smartRow('稍后阅读', 'readlater', this.controller.readLaterCount)
            }
            .padding({ left: 8, right: 8, bottom: 8 })
          }

          if (this.controller.syncing && this.controller.feeds.length === 0) {
            ListItem() {
              Row({ space: 8 }) {
                LoadingProgress()
                  .width(16)
                  .height(16)
                  .color($r('app.color.accent_soft_text'))
                Text('正在加载订阅目录...')
                  .fontSize(12)
                  .fontColor($r('app.color.text_muted'))
              }
              .width('100%')
              .padding({ left: 16, right: 12, top: 10, bottom: 10 })
            }
          }

          ForEach(this.buildSidebarNodes(), (node: SidebarNode) => {
            if (node.kind === 'header') {
              ListItem() {
                Text(node.title)
                  .fontSize(11)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_subtle'))
                  .padding({ left: 16, top: 10, bottom: 4 })
              }
            } else if (node.kind === 'folder' && node.folder) {
              ListItem() {
                Row({ space: 4 }) {
                  Button({ type: ButtonType.Circle }) {
                    if (this.isFolderCollapsed(node.folder.id)) {
                      SymbolGlyph($r('sys.symbol.chevron_right'))
                        .fontSize(14)
                        .fontColor([$r('app.color.text_muted')])
                    } else {
                      SymbolGlyph($r('sys.symbol.chevron_down'))
                        .fontSize(14)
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
                    if (node.folder) {
                      this.controller.toggleFolderCollapsed(node.folder.id);
                    }
                  })

                  Row({ space: 8 }) {
                    SymbolGlyph($r('sys.symbol.folder_fill'))
                      .fontSize(14)
                      .fontColor([$r('app.color.accent_soft_text')])
                    Text(node.folder.name)
                      .fontSize(13)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(
                        this.controller.scope.scope === 'folder' && this.controller.scope.targetId === node.folder.id
                          ? $r('app.color.accent_soft_text')
                          : $r('app.color.text_secondary')
                      )
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    if (this.folderUnreadCount(node.folder.id) > 0) {
                      Text(String(this.folderUnreadCount(node.folder.id)))
                        .fontSize(11)
                        .fontColor($r('app.color.text_muted'))
                    }
                  }
                  .layoutWeight(1)
                  .constraintSize({ minHeight: 40 })
                  .padding({ left: 4, right: 12, top: 8, bottom: 8 })
                  .backgroundColor(
                    this.controller.scope.scope === 'folder' && this.controller.scope.targetId === node.folder.id
                      ? $r('app.color.accent_soft_bg')
                      : Color.Transparent
                  )
                  .borderRadius(10)
                  .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                  .onClick(() => {
                    if (node.folder) {
                      this.selectScope({ scope: 'folder', targetId: node.folder.id, label: node.folder.name });
                    }
                  })
                }
                .width('100%')
                .padding({ left: 4, right: 4 })
              }
            } else if (node.kind === 'feed' && node.feed) {
              ListItem() {
                Row({ space: 6 }) {
                  Row({ space: 8 }) {
                    CachedRemoteImage({
                      controller: this.controller,
                      rawUrl: node.feed.icon_url ?? '',
                      refererUrl: node.feed.site_url || node.feed.feed_url,
                      imgWidth: 20,
                      imgHeight: 20,
                      radius: 5,
                      fallbackText: node.feed.title || 'F'
                    })
                    Text(node.feed.title || node.feed.feed_url)
                      .fontSize(13)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                      .fontColor(
                        this.controller.scope.scope === 'feed' && this.controller.scope.targetId === node.feed.id
                          ? $r('app.color.accent_soft_text')
                          : $r('app.color.text_main')
                      )
                    if (node.feed.is_pinned) {
                      SymbolGlyph($r('sys.symbol.pin_fill'))
                        .fontSize(12)
                        .fontColor([$r('app.color.accent_soft_text')])
                    }
                    if (node.feed.last_error) {
                      SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
                        .fontSize(13)
                        .fontColor([$r('app.color.warning_text')])
                    }
                    if (node.feed.unread_count > 0) {
                      Text(String(node.feed.unread_count))
                        .fontSize(11)
                        .fontColor($r('app.color.text_muted'))
                    }
                  }
                  .layoutWeight(1)
                  .constraintSize({ minHeight: 40 })
                  .padding({ left: node.indented ? 22 : 12, right: 4, top: 8, bottom: 8 })
                  .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                  .onClick(() => {
                    if (node.feed) {
                      this.selectScope({ scope: 'feed', targetId: node.feed.id, label: node.feed.title || node.feed.feed_url });
                    }
                  })

                  CircleIconButton({
                    symbol: $r('sys.symbol.dot_grid_1x2'),
                    iconSize: 15,
                    btnSize: 40,
                    bgColor: Color.Transparent,
                    iconColor: $r('app.color.text_subtle'),
                    label: '订阅操作菜单',
                    hasMenu: true,
                    menuBuilder: (): void => {
                      if (node.feed) {
                        this.feedContextMenuBuilder(node.feed);
                      }
                    }
                  })
                }
                .width('100%')
                .borderRadius(10)
                .backgroundColor(
                  this.controller.highlightFeedId === node.feed.id
                    ? $r('app.color.surface_selected')
                    : (this.controller.scope.scope === 'feed' && this.controller.scope.targetId === node.feed.id
                      ? $r('app.color.accent_soft_bg')
                      : Color.Transparent)
                )
                .bindContextMenu(this.feedContextMenuBuilder(node.feed), ResponseType.RightClick)
              }
              .padding({ left: 4, right: 4 })
            } else if (node.kind === 'tag' && node.tag) {
              ListItem() {
                Row() {
                  Text(`# ${node.tag.name}`)
                    .fontSize(13)
                    .fontColor(
                      this.controller.scope.scope === 'tag' && this.controller.scope.targetId === node.tag.id
                        ? $r('app.color.accent_soft_text')
                        : $r('app.color.text_secondary')
                    )
                }
                .width('100%')
                .constraintSize({ minHeight: 40 })
                .padding({ left: 16, right: 12, top: 8, bottom: 8 })
                .borderRadius(10)
                .backgroundColor(
                  this.controller.scope.scope === 'tag' && this.controller.scope.targetId === node.tag.id
                    ? $r('app.color.accent_soft_bg')
                    : Color.Transparent
                )
                .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                .onClick(() => {
                  if (node.tag) {
                    this.selectScope({ scope: 'tag', targetId: node.tag.id, label: `# ${node.tag.name}` });
                  }
                })
              }
            }
          }, (node: SidebarNode) => node.key)
        }
        .layoutWeight(1)
        .width('100%')
        .contentEndOffset(this.controller.bottomAvoidVp + 12)
      }
      .width('100%')
      .height('100%')
      .backgroundColor($r('app.color.surface_secondary'))

      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.showAddSheet, this.addFeedSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.showAddSheet = false;
          }
        })

      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.showManageSheet, this.manageFolderTagSheetBuilder(), {
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.showManageSheet = false;
          }
        })
    }
    .width('100%')
    .height('100%')
  }

  @Builder
  private manageFolderTagSheetBuilder() {
    FolderTagManageSheet({ controller: this.controller })
  }
}
