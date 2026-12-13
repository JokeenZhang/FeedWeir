import { CachedRemoteImage } from '../components/CachedRemoteImage';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { PageHeader } from '../components/PageHeader';
import { Feed, Folder, ScopeFilter, ScopeType, Tag } from '../model/Types';
import { AppController } from '../state/AppController';

@ComponentV2
export struct SidebarView {
  @Param @Require controller: AppController;
  @Event onScopeSelected: () => void = () => {};
  @Event onOpenSettings: () => void = () => {};

  @Local private showAddSheet: boolean = false;
  @Local private feedUrlInput: string = '';
  @Local private addingFeed: boolean = false;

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
            symbol: $r('sys.symbol.arrow_clockwise'),
            iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
            bgColor: $r('app.color.surface_subtle'),
            iconColor: $r('app.color.text_secondary'),
            enabledBtn: !this.controller.syncing,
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

        List({ space: 2 }) {
          ListItem() {
            Column({ space: 2 }) {
              this.smartRow('全部文章', 'all', this.controller.totalEntries)
              this.smartRow('阅读', 'unread', this.controller.totalUnread)
              this.smartRow('稍后阅读', 'readlater', this.controller.readLaterCount)
            }
            .padding({ left: 8, right: 8, bottom: 8 })
          }

          if (this.controller.folders.length > 0) {
            ListItem() {
              Text('文件夹')
                .fontSize(11)
                .fontWeight(FontWeight.Medium)
                .fontColor($r('app.color.text_subtle'))
                .padding({ left: 16, top: 8, bottom: 4 })
            }
            ForEach(this.controller.folders, (folder: Folder) => {
              ListItem() {
                Row({ space: 8 }) {
                  SymbolGlyph($r('sys.symbol.folder_fill'))
                    .fontSize(14)
                    .fontColor([$r('app.color.accent_soft_text')])
                  Text(folder.name)
                    .fontSize(13)
                    .fontColor(
                      this.controller.scope.scope === 'folder' && this.controller.scope.targetId === folder.id
                        ? $r('app.color.accent_soft_text')
                        : $r('app.color.text_secondary')
                    )
                }
                .width('100%')
                .constraintSize({ minHeight: 40 })
                .padding({ left: 16, right: 12, top: 8, bottom: 8 })
                .backgroundColor(
                  this.controller.scope.scope === 'folder' && this.controller.scope.targetId === folder.id
                    ? $r('app.color.accent_soft_bg')
                    : Color.Transparent
                )
                .borderRadius(10)
                .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                .onClick(() => {
                  this.selectScope({ scope: 'folder', targetId: folder.id, label: folder.name });
                })
              }
            }, (folder: Folder) => `fld_${folder.id}`)
          }

          ListItem() {
            Text('订阅源')
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_subtle'))
              .padding({ left: 16, top: 10, bottom: 4 })
          }

          ForEach(this.controller.feeds, (feed: Feed) => {
            ListItem() {
              Row({ space: 8 }) {
                CachedRemoteImage({
                  controller: this.controller,
                  rawUrl: feed.icon_url ?? '',
                  refererUrl: feed.site_url || feed.feed_url,
                  imgWidth: 20,
                  imgHeight: 20,
                  radius: 5,
                  fallbackText: feed.title || 'F'
                })
                Text(feed.title || feed.feed_url)
                  .fontSize(13)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)
                  .fontColor(
                    this.controller.scope.scope === 'feed' && this.controller.scope.targetId === feed.id
                      ? $r('app.color.accent_soft_text')
                      : $r('app.color.text_main')
                  )
                if (feed.last_error) {
                  SymbolGlyph($r('sys.symbol.exclamationmark_triangle'))
                    .fontSize(13)
                    .fontColor([$r('app.color.warning_text')])
                }
                if (feed.unread_count > 0) {
                  Text(String(feed.unread_count))
                    .fontSize(11)
                    .fontColor($r('app.color.text_muted'))
                }
              }
              .width('100%')
              .constraintSize({ minHeight: 40 })
              .padding({ left: 14, right: 12, top: 8, bottom: 8 })
              .borderRadius(10)
              .backgroundColor(
                this.controller.scope.scope === 'feed' && this.controller.scope.targetId === feed.id
                  ? $r('app.color.accent_soft_bg')
                  : Color.Transparent
              )
              .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
              .onClick(() => {
                this.selectScope({ scope: 'feed', targetId: feed.id, label: feed.title });
              })
            }
          }, (feed: Feed) => `feed_${feed.id}_${feed.unread_count}`)

          if (this.controller.tags.length > 0) {
            ListItem() {
              Text('标签')
                .fontSize(11)
                .fontWeight(FontWeight.Medium)
                .fontColor($r('app.color.text_subtle'))
                .padding({ left: 16, top: 10, bottom: 4 })
            }
            ForEach(this.controller.tags, (tag: Tag) => {
              ListItem() {
                Row() {
                  Text(`# ${tag.name}`)
                    .fontSize(13)
                    .fontColor(
                      this.controller.scope.scope === 'tag' && this.controller.scope.targetId === tag.id
                        ? $r('app.color.accent_soft_text')
                        : $r('app.color.text_secondary')
                    )
                }
                .width('100%')
                .constraintSize({ minHeight: 40 })
                .padding({ left: 16, right: 12, top: 8, bottom: 8 })
                .borderRadius(10)
                .backgroundColor(
                  this.controller.scope.scope === 'tag' && this.controller.scope.targetId === tag.id
                    ? $r('app.color.accent_soft_bg')
                    : Color.Transparent
                )
                .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
                .onClick(() => {
                  this.selectScope({ scope: 'tag', targetId: tag.id, label: `# ${tag.name}` });
                })
              }
            }, (tag: Tag) => `tag_${tag.id}`)
          }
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
    }
    .width('100%')
    .height('100%')
  }
}
