import { bundleManager } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { HeaderGradientBlurOverlay } from '../components/HeaderGradientBlurOverlay';
import { PageHeader } from '../components/PageHeader';
import { ReaderTheme, ServerProfile, TokenSession } from '../model/Types';
import { AppController } from '../state/AppController';
import { appLogger } from '../utils/AppLogger';

@ComponentV2
export struct SettingsView {
  @Param @Require controller: AppController;
  @Param showBack: boolean = true;
  @Param bottomDockPadding: number = 0;
  @Param useNativeTitleBar: boolean = false;
  @Param nativeHeaderHeightVp: number = 0;
  @Param externalScroller: Scroller | undefined = undefined;
  @Event onClose: () => void = () => {};

  @Local private tokens: TokenSession[] = [];
  @Local private loadingTokens: boolean = false;
  @Local private scrolledDown: boolean = false;
  @Local private serverSheetOpen: boolean = false;
  @Local private logSheetOpen: boolean = false;
  @Local private logPreviewText: string = '';
  @Local private recoveryWindow: string = '24h';
  @Local private recoveryIgnoreCache: boolean = false;
  @Local private recoveryMedia: boolean = true;
  @Local private recoveryFulltext: boolean = true;
  @Local private appVersionName: string = '';
  private readonly scroller: Scroller = new Scroller();

  private activeScroller(): Scroller {
    return this.externalScroller ?? this.scroller;
  }

  aboutToAppear(): void {
    this.loadAppVersion();
    void this.loadTokens();
    this.controller.refreshLogSize();
    void this.controller.refreshRecoveryStatusOnce();
  }

  private loadAppVersion(): void {
    try {
      const info = bundleManager.getBundleInfoForSelfSync(
        bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT
      );
      if (info && info.versionName) {
        this.appVersionName = info.versionName;
      }
    } catch (err) {
      appLogger.debug('SettingsView', `loadAppVersion unavailable: ${String(err)}`);
    }
  }

  private copyLogsToClipboard(): void {
    try {
      const content = this.controller.getDiagnosticLogsText(400);
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, content);
      pasteboard.getSystemPasteboard().setDataSync(data);
      this.controller.showToast('已复制客户端脱敏日志');
    } catch (err) {
      this.controller.showToast(`复制失败：${String(err)}`);
    }
  }

  private confirmClearLogs(): void {
    this.getUIContext().showAlertDialog({
      title: '清空客户端日志？',
      message: '清空后本地已保存的历史排障记录将被删除。',
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: '取消',
        action: () => {}
      },
      secondaryButton: {
        value: '确认清空',
        fontColor: $r('app.color.danger_text'),
        action: () => {
          this.controller.clearClientLogs();
          this.logPreviewText = '';
        }
      }
    });
  }

  private headerHeight(): number {
    if (this.useNativeTitleBar) {
      return this.nativeHeaderHeightVp > 0 ? this.nativeHeaderHeightVp : this.controller.topAvoidVp + 56;
    }
    return this.controller.topAvoidVp + 62;
  }

  private async loadTokens(): Promise<void> {
    this.loadingTokens = true;
    try {
      this.tokens = await this.controller.listTokens();
    } catch {
      this.tokens = [];
    } finally {
      this.loadingTokens = false;
    }
  }

  private async handleRevokeToken(id: number): Promise<void> {
    try {
      await this.controller.revokeToken(id);
      this.tokens = this.tokens.filter((t) => t.id !== id);
      this.controller.showToast('已吊销该设备令牌');
    } catch (err) {
      this.controller.showToast((err as Error).message || '吊销失败');
    }
  }

  private confirmLogout(): void {
    this.getUIContext().showAlertDialog({
      title: '确认退出登录？',
      message: '退出后将清除本机登录令牌并回到服务器连接页面，本地已同步的文章副本不会破坏服务端数据。',
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: '取消',
        action: () => {}
      },
      secondaryButton: {
        value: '退出登录',
        fontColor: $r('app.color.danger_text'),
        action: () => {
          void this.controller.logout();
        }
      }
    });
  }

  private confirmClearCache(): void {
    this.getUIContext().showAlertDialog({
      title: '清理本地图片缓存？',
      message: `将释放约 ${this.formatBytes(this.controller.cacheSizeBytes)} 缓存空间，文章图片在联网查看时会自动重新拉取。`,
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: {
        value: '取消',
        action: () => {}
      },
      secondaryButton: {
        value: '确认清理',
        fontColor: $r('app.color.danger_text'),
        action: () => {
          this.controller.clearMediaCache();
        }
      }
    });
  }

  private formatBytes(bytes: number): string {
    if (bytes < 1024) {
      return `${bytes} B`;
    }
    if (bytes < 1024 * 1024) {
      return `${(bytes / 1024).toFixed(1)} KB`;
    }
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  @Builder
  private logPreviewSheetBuilder() {
    Column({ space: 12 }) {
      PageHeader({
        title: '客户端运行日志',
        subtitle: '已自动脱敏令牌、密码与查询参数',
        titleSize: 18
      })

      Scroll() {
        Text(this.logPreviewText || '（暂无日志记录）')
          .fontSize(11)
          .fontColor($r('app.color.text_secondary'))
          .width('100%')
          .copyOption(CopyOptions.LocalDevice)
      }
      .width('100%')
      .constraintSize({ minHeight: 160, maxHeight: 360 })
      .padding(12)
      .borderRadius(12)
      .backgroundColor($r('app.color.surface_subtle'))

      Row({ space: 10 }) {
        Button('复制全部')
          .type(ButtonType.Normal)
          .layoutWeight(1)
          .height(40)
          .fontSize(13)
          .borderRadius(10)
          .backgroundColor($r('app.color.accent_primary'))
          .fontColor($r('app.color.on_accent_text'))
          .stateStyles({
            pressed: { .opacity(0.75) },
            normal: { .opacity(1) }
          })
          .onClick(() => {
            this.copyLogsToClipboard();
          })

        Button('清空日志')
          .type(ButtonType.Normal)
          .layoutWeight(1)
          .height(40)
          .fontSize(13)
          .borderRadius(10)
          .backgroundColor($r('app.color.surface_subtle'))
          .fontColor($r('app.color.danger_text'))
          .stateStyles({
            pressed: { .opacity(0.75) },
            normal: { .opacity(1) }
          })
          .onClick(() => {
            this.confirmClearLogs();
          })
      }
      .width('100%')
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }

  @Builder
  private serverSwitcherSheetBuilder() {
    Column({ space: 12 }) {
      PageHeader({
        title: '切换服务器配置',
        subtitle: `共 ${this.controller.profiles.length} 个已保存节点`,
        titleSize: 18
      })

      ForEach(this.controller.profiles, (prof: ServerProfile) => {
        Row({ space: 10 }) {
          Column({ space: 2 }) {
            Text(prof.name || prof.localUrl || prof.remoteUrl)
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_main'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(prof.activeUrl || prof.localUrl || prof.remoteUrl)
              .fontSize(11)
              .fontColor($r('app.color.text_muted'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          Button(prof.id === this.controller.activeProfileId ? '当前' : '切换')
            .type(ButtonType.Normal)
            .fontSize(12)
            .height(40)
            .constraintSize({ minWidth: 58 })
            .padding({ left: 12, right: 12 })
            .borderRadius(10)
            .backgroundColor(
              prof.id === this.controller.activeProfileId
                ? $r('app.color.accent_soft_bg')
                : $r('app.color.accent_primary')
            )
            .fontColor(
              prof.id === this.controller.activeProfileId
                ? $r('app.color.accent_soft_text')
                : $r('app.color.on_accent_text')
            )
            .enabled(prof.id !== this.controller.activeProfileId)
            .stateStyles({
              pressed: { .opacity(0.75) },
              disabled: { .opacity(0.65) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.serverSheetOpen = false;
              if (this.showBack) {
                this.onClose();
              }
              void this.controller.connectProfile(prof.id);
            })
        }
        .width('100%')
        .padding(12)
        .borderRadius(12)
        .backgroundColor($r('app.color.surface_background'))
        .border({ width: 0.5, color: $r('app.color.card_border') })
      }, (prof: ServerProfile) => prof.id)
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }

  build() {
    Stack({ alignContent: Alignment.Top }) {
      Scroll(this.activeScroller()) {
        Column({ space: 14 }) {
          // Spacer under floating HDS header
          Column()
            .width('100%')
            .height(this.headerHeight())

          // Account & Server Card
          Column({ space: 12 }) {
            Text('当前账号与服务器')
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            Row({ space: 10 }) {
              Column({ space: 3 }) {
                Text(`${this.controller.user?.username ?? '-'}`)
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_main'))
                Text(
                  `${this.controller.user?.role === 'admin' ? '管理员' : '成员'} · ${this.controller.connectedUrl || '离线模式'}`
                )
                  .fontSize(12)
                  .fontColor($r('app.color.text_muted'))
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Button('退出登录')
                .type(ButtonType.Normal)
                .fontSize(12)
                .height(40)
                .padding({ left: 12, right: 12 })
                .borderRadius(10)
                .backgroundColor($r('app.color.danger_soft_bg'))
                .fontColor($r('app.color.danger_text'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.confirmLogout();
                })
            }
            .width('100%')

            if (this.controller.profiles.length > 0) {
              Button(`切换服务器节点（${this.controller.profiles.length} 个配置）`)
                .type(ButtonType.Normal)
                .width('100%')
                .height(40)
                .fontSize(13)
                .borderRadius(10)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_secondary'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.serverSheetOpen = true;
                })
            }
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          // Sync & Media Cache Card
          Column({ space: 12 }) {
            Text('离线同步与磁盘缓存')
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            Row({ space: 10 }) {
              Button(this.controller.syncing ? '同步中...' : '增量同步')
                .type(ButtonType.Normal)
                .layoutWeight(1)
                .height(40)
                .fontSize(13)
                .borderRadius(10)
                .backgroundColor($r('app.color.accent_primary'))
                .fontColor($r('app.color.on_accent_text'))
                .enabled(!this.controller.syncing)
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  disabled: { .opacity(0.45) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.syncNow(false);
                })

              Button('全量重建缓存')
                .type(ButtonType.Normal)
                .layoutWeight(1)
                .height(40)
                .fontSize(13)
                .borderRadius(10)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_secondary'))
                .enabled(!this.controller.syncing)
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  disabled: { .opacity(0.45) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  void this.controller.syncNow(true);
                })
            }
            .width('100%')

            Row() {
              Text(`本地图片缓存：${this.formatBytes(this.controller.cacheSizeBytes)}`)
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
              Blank()
              Button('清理缓存')
                .type(ButtonType.Normal)
                .fontSize(12)
                .height(40)
                .padding({ left: 12, right: 12 })
                .borderRadius(10)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_secondary'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.confirmClearCache();
                })
            }
            .width('100%')
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          // Network Recovery & Media Backfill Card
          Column({ space: 12 }) {
            Text('网络恢复与统一补拉')
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            Text('Wi-Fi 波动或断网恢复后，可一键重拉退避订阅源并补抓缺失配图与全文（不改变自动清理规则）。')
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
              .width('100%')

            Row({ space: 8 }) {
              ForEach(['24h', '7d', 'unread'], (w: string) => {
                Button(w === '24h' ? '近 24 小时' : w === '7d' ? '近 7 天' : '全部未读', {
                  type: ButtonType.Normal
                })
                  .layoutWeight(1)
                  .height(40)
                  .padding({ left: 4, right: 4 })
                  .fontSize(12)
                  .borderRadius(10)
                  .backgroundColor(
                    this.recoveryWindow === w
                      ? $r('app.color.accent_primary')
                      : $r('app.color.surface_subtle')
                  )
                  .fontColor(
                    this.recoveryWindow === w
                      ? $r('app.color.on_accent_text')
                      : $r('app.color.text_secondary')
                  )
                  .enabled(!this.controller.recoveryRunning)
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    disabled: { .opacity(0.45) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    this.recoveryWindow = w;
                  })
              }, (w: string) => `rec_w_${w}`)
            }
            .width('100%')

            Row() {
              Text('忽略缓存强制抓取（跳过 304）')
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.recoveryIgnoreCache })
                .selectedColor($r('app.color.accent_primary'))
                .switchPointColor($r('app.color.on_accent_text'))
                .switchStyle({ unselectedColor: $r('app.color.input_border') })
                .enabled(!this.controller.recoveryRunning)
                .accessibilityText('切换忽略缓存强制抓取')
                .onChange((isOn: boolean) => {
                  this.recoveryIgnoreCache = isOn;
                })
            }
            .width('100%')

            Row() {
              Text('同时补抓缺失图片与全文')
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
                .layoutWeight(1)
              Toggle({ type: ToggleType.Switch, isOn: this.recoveryMedia && this.recoveryFulltext })
                .selectedColor($r('app.color.accent_primary'))
                .switchPointColor($r('app.color.on_accent_text'))
                .switchStyle({ unselectedColor: $r('app.color.input_border') })
                .enabled(!this.controller.recoveryRunning)
                .accessibilityText('切换同时补抓缺失图片与全文')
                .onChange((isOn: boolean) => {
                  this.recoveryMedia = isOn;
                  this.recoveryFulltext = isOn;
                })
            }
            .width('100%')

            Button(this.controller.recoveryRunning ? '正在后台补拉…' : '开始统一补拉')
              .type(ButtonType.Normal)
              .width('100%')
              .height(40)
              .fontSize(13)
              .borderRadius(10)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .enabled(!this.controller.recoveryRunning)
              .stateStyles({
                pressed: { .opacity(0.75) },
                disabled: { .opacity(0.45) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                void this.controller.startRecovery({
                  window: this.recoveryWindow,
                  feed_scope: 'all',
                  refresh_feeds: true,
                  ignore_cache: this.recoveryIgnoreCache,
                  backfill_media: this.recoveryMedia,
                  backfill_fulltext: this.recoveryFulltext
                });
              })

            if (this.controller.recoverySummary.length > 0) {
              Text(this.controller.recoverySummary)
                .fontSize(12)
                .fontColor($r('app.color.text_muted'))
                .width('100%')
            }
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          // Diagnostics & Client Logs Card
          Column({ space: 10 }) {
            Text('客户端日志与诊断')
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            Text(`本地滚动日志：${this.formatBytes(this.controller.logSizeBytes)}（已脱敏，提问排障时可复制发送）`)
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
              .width('100%')

            Row({ space: 10 }) {
              Button('查看日志')
                .type(ButtonType.Normal)
                .layoutWeight(1)
                .height(40)
                .fontSize(13)
                .borderRadius(10)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_secondary'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.controller.refreshLogSize();
                  this.logPreviewText = this.controller.getDiagnosticLogsText(400);
                  this.logSheetOpen = true;
                })

              Button('复制日志')
                .type(ButtonType.Normal)
                .layoutWeight(1)
                .height(40)
                .fontSize(13)
                .borderRadius(10)
                .backgroundColor($r('app.color.surface_subtle'))
                .fontColor($r('app.color.text_secondary'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.copyLogsToClipboard();
                })
            }
            .width('100%')
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          // Reading Typography Card
          Column({ space: 12 }) {
            Text('默认阅读排版')
              .fontSize(15)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            Row({ space: 8 }) {
              ForEach(['auto', 'light', 'sepia', 'dark'] as ReaderTheme[], (theme: ReaderTheme) => {
                Button(theme === 'auto' ? '跟随系统' : theme === 'light' ? '纯白' : theme === 'sepia' ? '羊皮纸' : '夜间', {
                  type: ButtonType.Normal
                })
                  .layoutWeight(1)
                  .height(40)
                  .padding({ left: 4, right: 4 })
                  .fontSize(12)
                  .borderRadius(10)
                  .backgroundColor(
                    this.controller.readerTheme === theme
                      ? $r('app.color.accent_primary')
                      : $r('app.color.surface_subtle')
                  )
                  .fontColor(
                    this.controller.readerTheme === theme
                      ? $r('app.color.on_accent_text')
                      : $r('app.color.text_secondary')
                  )
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    this.controller.setReaderTypography(theme);
                  })
              }, (theme: ReaderTheme) => theme)
            }
            .width('100%')

            Row({ space: 10 }) {
              Text(`字号 ${this.controller.fontSize}px`)
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
                .width(84)
              Slider({ value: this.controller.fontSize, min: 14, max: 24, step: 1 })
                .layoutWeight(1)
                .trackColor($r('app.color.surface_subtle'))
                .selectedColor($r('app.color.accent_primary'))
                .blockColor($r('app.color.accent_primary'))
                .onChange((v: number) => {
                  this.controller.setReaderTypography(undefined, v, undefined);
                })
            }
            .width('100%')

            Row({ space: 10 }) {
              Text(`行距 ${this.controller.lineHeight.toFixed(2)}`)
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
                .width(84)
              Slider({ value: this.controller.lineHeight * 100, min: 130, max: 240, step: 5 })
                .layoutWeight(1)
                .trackColor($r('app.color.surface_subtle'))
                .selectedColor($r('app.color.accent_primary'))
                .blockColor($r('app.color.accent_primary'))
                .onChange((v: number) => {
                  this.controller.setReaderTypography(undefined, undefined, v / 100);
                })
            }
            .width('100%')

            Row({ space: 8 }) {
              Text('正文宽度')
                .fontSize(13)
                .fontColor($r('app.color.text_secondary'))
                .width(64)
              ForEach([640, 720, 860, 0], (w: number) => {
                Button(w === 0 ? '自适应' : `${w}px`, { type: ButtonType.Normal })
                  .layoutWeight(1)
                  .height(40)
                  .padding({ left: 4, right: 4 })
                  .fontSize(12)
                  .borderRadius(10)
                  .backgroundColor(
                    this.controller.readerWidthPx === w
                      ? $r('app.color.accent_primary')
                      : $r('app.color.surface_subtle')
                  )
                  .fontColor(
                    this.controller.readerWidthPx === w
                      ? $r('app.color.on_accent_text')
                      : $r('app.color.text_secondary')
                  )
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    this.controller.setReaderWidthPx(w);
                  })
              }, (w: number) => `rw_${w}`)
            }
            .width('100%')

            Row() {
              Column({ space: 2 }) {
                Text('侧边备注展示')
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_main'))
                Text('跨设备同步文章划线与评论展示偏好')
                  .fontSize(11)
                  .fontColor($r('app.color.text_muted'))
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.controller.annotationMarginNotes })
                .selectedColor($r('app.color.accent_primary'))
                .switchPointColor($r('app.color.on_accent_text'))
                .switchStyle({ unselectedColor: $r('app.color.input_border') })
                .accessibilityText('切换侧边备注展示')
                .onChange((isOn: boolean) => {
                  this.controller.setAnnotationMarginNotes(isOn);
                })
            }
            .width('100%')

            Row() {
              Column({ space: 2 }) {
                Text('跨源严格 URL 去重')
                  .fontSize(13)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_main'))
                Text(
                  this.controller.capabilities.cross_feed_dedup
                    ? '按规范链接合并重复文章，不覆盖受保护内容'
                    : '当前服务端暂不支持，请升级服务端后启用'
                )
                  .fontSize(11)
                  .fontColor($r('app.color.text_muted'))
              }
              .layoutWeight(1)
              .alignItems(HorizontalAlign.Start)

              Toggle({ type: ToggleType.Switch, isOn: this.controller.crossFeedDedupEnabled })
                .selectedColor($r('app.color.accent_primary'))
                .switchPointColor($r('app.color.on_accent_text'))
                .switchStyle({ unselectedColor: $r('app.color.input_border') })
                .enabled(this.controller.capabilities.cross_feed_dedup)
                .accessibilityText('切换跨源严格 URL 去重')
                .onChange((isOn: boolean) => {
                  if (isOn !== this.controller.crossFeedDedupEnabled) {
                    void this.controller.setCrossFeedDedupEnabled(isOn);
                  }
                })
            }
            .width('100%')
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          // Active Client Sessions / Tokens
          Column({ space: 10 }) {
            Row() {
              Text('已登录设备令牌')
                .fontSize(15)
                .fontWeight(FontWeight.Bold)
                .fontColor($r('app.color.text_main'))
              Blank()
              CircleIconButton({
                symbol: $r('sys.symbol.arrow_clockwise'),
                iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
                bgColor: $r('app.color.surface_subtle'),
                iconColor: $r('app.color.text_secondary'),
                enabledBtn: !this.loadingTokens,
                label: '刷新令牌列表',
                onTap: () => {
                  void this.loadTokens();
                }
              })
            }
            .width('100%')

            ForEach(this.tokens, (tok: TokenSession) => {
              Row({ space: 8 }) {
                Column({ space: 2 }) {
                  Text(`${tok.client_name || tok.client_type}${tok.is_current ? ' (本机)' : ''}`)
                    .fontSize(13)
                    .fontWeight(tok.is_current ? FontWeight.Bold : FontWeight.Normal)
                    .fontColor($r('app.color.text_main'))
                  Text(`类型: ${tok.client_type} · 创建: ${tok.created_at.substring(0, 10)}`)
                    .fontSize(11)
                    .fontColor($r('app.color.text_muted'))
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                if (!tok.is_current) {
                  Button('吊销')
                    .type(ButtonType.Normal)
                    .fontSize(12)
                    .height(40)
                    .constraintSize({ minWidth: 54 })
                    .padding({ left: 10, right: 10 })
                    .borderRadius(10)
                    .backgroundColor($r('app.color.danger_soft_bg'))
                    .fontColor($r('app.color.danger_text'))
                    .stateStyles({
                      pressed: { .opacity(0.75) },
                      normal: { .opacity(1) }
                    })
                    .onClick(() => {
                      void this.handleRevokeToken(tok.id);
                    })
                }
              }
              .width('100%')
              .padding({ top: 4, bottom: 4 })
            }, (tok: TokenSession) => `tok_${tok.id}`)
          }
          .padding(16)
          .borderRadius(16)
          .backgroundColor($r('app.color.surface_background'))
          .border({ width: 0.5, color: $r('app.color.card_border') })

          if (this.appVersionName.length > 0 || this.controller.serverVersion.length > 0) {
            Text(
              `讯堰 FeedWeir · HarmonyOS${this.appVersionName ? ` v${this.appVersionName}` : ''}${
                this.controller.serverVersion ? ` · Server ${this.controller.serverVersion}` : ''
              }`
            )
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
              .width('100%')
              .textAlign(TextAlign.Center)
              .padding({ top: 4, bottom: 2 })
          }

          Column()
            .width('100%')
            .height(this.bottomDockPadding > 0 ? this.bottomDockPadding : this.controller.bottomAvoidVp + 24)
        }
        .padding({
          left: Math.max(14, this.controller.leftCutoutVp),
          right: Math.max(14, this.controller.rightCutoutVp)
        })
        .width('100%')
        .constraintSize({ maxWidth: 680 })
      }
      .width('100%')
      .height('100%')
      .scrollBar(BarState.Off)
      .backgroundColor($r('app.color.page_background'))
      .onDidScroll(() => {
        const y = this.activeScroller().currentOffset()?.yOffset ?? 0;
        const next = Number.isFinite(y) && y > 8;
        if (next !== this.scrolledDown) {
          this.scrolledDown = next;
        }
      })

      HeaderGradientBlurOverlay({
        headerHeight: this.headerHeight(),
        active: this.scrolledDown,
        suppressed: false
      })

      if (!this.useNativeTitleBar) {
        Column() {
          PageHeader({
            title: '设置',
            subtitle: '账号、同步与阅读偏好',
            titleSize: 20,
            showBack: this.showBack,
            onBack: () => {
              this.onClose();
            },
            hasTrailing: false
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

      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.serverSheetOpen, this.serverSwitcherSheetBuilder(), {
          detents: [SheetSize.FIT_CONTENT],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.serverSheetOpen = false;
          }
        })

      Column()
        .width(0)
        .height(0)
        .hitTestBehavior(HitTestMode.None)
        .bindSheet(this.logSheetOpen, this.logPreviewSheetBuilder(), {
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          dragBar: true,
          showClose: true,
          backgroundColor: $r('app.color.page_background'),
          onDisappear: () => {
            this.logSheetOpen = false;
          }
        })
    }
    .width('100%')
    .height('100%')
  }
}
