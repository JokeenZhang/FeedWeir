import { pasteboard } from '@kit.BasicServicesKit';
import { PageHeader } from '../components/PageHeader';
import { ServerProfile } from '../model/Types';
import { normalizeServerUrl } from '../network/ServerProbe';
import { AppController } from '../state/AppController';

interface UiErrorLike {
  code?: number;
  message?: string;
}

function formatUiError(err: Object, fallback: string): string {
  const e = err as UiErrorLike;
  const msg = typeof e.message === 'string' ? e.message.trim() : '';
  const code = typeof e.code === 'number' ? e.code : 0;
  if (msg) {
    return msg;
  }
  if (code) {
    return `${fallback} (${code})`;
  }
  return fallback;
}

@ComponentV2
export struct AuthView {
  @Param @Require controller: AppController;

  @Local editingId: string = '';
  @Local formName: string = '';
  @Local formLocalUrl: string = '';
  @Local formRemoteUrl: string = '';
  @Local probeStatus: string = '';
  @Local probeLoading: boolean = false;
  @Local username: string = '';
  @Local password: string = '';
  @Local formError: string = '';
  @Local submitting: boolean = false;
  @Local showProfileEditor: boolean = false;
  @Local private logSheetOpen: boolean = false;
  @Local private logPreviewText: string = '';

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

      Button('复制全部')
        .type(ButtonType.Normal)
        .width('100%')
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
    }
    .width('100%')
    .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
  }

  aboutToAppear(): void {
    const active = this.controller.profiles.find((p) => p.id === this.controller.activeProfileId);
    if (active) {
      this.loadDraftFromProfile(active);
      this.showProfileEditor = false;
    } else if (this.controller.profiles.length === 0) {
      this.startNewProfile();
    }
  }

  private startNewProfile(): void {
    this.editingId = `srv_${Date.now()}`;
    this.formName = '';
    this.formLocalUrl = '';
    this.formRemoteUrl = '';
    this.probeStatus = '';
    this.formError = '';
    this.showProfileEditor = true;
  }

  private loadDraftFromProfile(profile: ServerProfile): void {
    this.editingId = profile.id;
    this.formName = profile.name;
    this.formLocalUrl = profile.localUrl;
    this.formRemoteUrl = profile.remoteUrl;
    this.username = profile.username;
    this.probeStatus = '';
    this.formError = '';
  }

  private resolveFormEndpoints(): void {
    const localEmpty = !this.formLocalUrl.trim();
    const remoteEmpty = !this.formRemoteUrl.trim();
    if (localEmpty && remoteEmpty) {
      const candidate = normalizeServerUrl(this.formName);
      if (candidate) {
        this.formLocalUrl = candidate;
        this.formName = '';
      }
    }
  }

  private async runProbeOnly(): Promise<void> {
    this.probeLoading = true;
    this.probeStatus = '';
    this.formError = '';
    try {
      this.resolveFormEndpoints();
      const res = await this.controller.probeUrls(this.formLocalUrl, this.formRemoteUrl);
      const tag = res.source === 'local' ? '内网直连' : '外网通道';
      this.probeStatus = `${tag}连通成功：${res.url} (${res.latencyMs}ms)`;
    } catch (err) {
      this.formError = formatUiError(err as Object, '探测失败');
    } finally {
      this.probeLoading = false;
    }
  }

  private async saveAndConnectProfile(): Promise<void> {
    this.submitting = true;
    this.formError = '';
    try {
      this.resolveFormEndpoints();
      await this.controller.saveProfile({
        id: this.editingId || `srv_${Date.now()}`,
        name: this.formName,
        localUrl: this.formLocalUrl,
        remoteUrl: this.formRemoteUrl,
        activeUrl: '',
        username: this.username,
        role: '',
        token: ''
      });
      this.showProfileEditor = false;
    } catch (err) {
      this.formError = formatUiError(err as Object, '保存服务器配置失败');
    } finally {
      this.submitting = false;
    }
  }

  private async submitLogin(): Promise<void> {
    if (!this.username.trim() || !this.password) {
      this.formError = '请输入用户名和密码';
      return;
    }
    this.submitting = true;
    this.formError = '';
    try {
      await this.controller.login(this.username.trim(), this.password);
      this.password = '';
    } catch (err) {
      this.formError = formatUiError(err as Object, '登录失败');
    } finally {
      this.submitting = false;
    }
  }

  build() {
    Scroll() {
      Column({ space: 16 }) {
        Column({ space: 6 }) {
          Text('讯堰 FeedWeir')
            .fontSize(26)
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_main'))
          Text('连接自托管 NAS RSS 服务（HarmonyOS 7 原生客户端）')
            .fontSize(13)
            .fontColor($r('app.color.text_muted'))
        }
        .alignItems(HorizontalAlign.Center)
        .margin({ top: 16, bottom: 4 })

        // Server profile picker
        Column({ space: 10 }) {
          Row() {
            Text('服务器配置')
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_main'))
            Blank()
            if (this.controller.profiles.length > 0) {
              Button(this.showProfileEditor ? '取消' : '新增服务器')
                .type(ButtonType.Normal)
                .fontSize(12)
                .height(40)
                .borderRadius(8)
                .backgroundColor(
                  this.showProfileEditor ? $r('app.color.surface_subtle') : $r('app.color.accent_soft_bg')
                )
                .fontColor(
                  this.showProfileEditor ? $r('app.color.text_secondary') : $r('app.color.accent_soft_text')
                )
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  if (this.showProfileEditor) {
                    this.showProfileEditor = false;
                  } else {
                    this.startNewProfile();
                  }
                })
            }
          }
          .width('100%')

          if (this.controller.profiles.length > 0) {
            ForEach(this.controller.profiles, (item: ServerProfile) => {
              Row({ space: 8 }) {
                Column({ space: 2 }) {
                  Text(item.name || item.localUrl || item.remoteUrl)
                    .fontSize(14)
                    .fontWeight(item.id === this.controller.activeProfileId ? FontWeight.Bold : FontWeight.Normal)
                    .fontColor($r('app.color.text_main'))
                  Text(item.localUrl || item.remoteUrl)
                    .fontSize(11)
                    .fontColor($r('app.color.text_muted'))
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                Button('编辑')
                  .type(ButtonType.Normal)
                  .fontSize(12)
                  .height(40)
                  .padding({ left: 10, right: 10 })
                  .borderRadius(8)
                  .backgroundColor($r('app.color.surface_subtle'))
                  .fontColor($r('app.color.text_secondary'))
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    this.loadDraftFromProfile(item);
                    this.showProfileEditor = true;
                  })

                Button('删除')
                  .type(ButtonType.Normal)
                  .fontSize(12)
                  .height(40)
                  .padding({ left: 10, right: 10 })
                  .borderRadius(8)
                  .backgroundColor($r('app.color.danger_soft_bg'))
                  .fontColor($r('app.color.danger_text'))
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    void this.controller.deleteProfile(item.id);
                  })
              }
              .width('100%')
              .padding(10)
              .borderRadius(10)
              .backgroundColor(
                item.id === this.controller.activeProfileId
                  ? $r('app.color.surface_selected')
                  : $r('app.color.surface_secondary')
              )
              .border({
                width: 1,
                color: item.id === this.controller.activeProfileId
                  ? $r('app.color.accent_border')
                  : $r('app.color.divider')
              })
              .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.99 })
              .onClick(() => {
                this.username = item.username;
                this.showProfileEditor = false;
                void this.controller.connectProfile(item.id);
              })
            }, (item: ServerProfile) => item.id)
          }

          if (this.showProfileEditor || this.controller.profiles.length === 0) {
            Column({ space: 10 }) {
              Column({ space: 4 }) {
                Text('内网地址（优先，需含 http:// 或 https://）')
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_secondary'))
                  .width('100%')
                TextInput({ placeholder: '例如 http://192.168.1.100:8080', text: this.formLocalUrl })
                  .height(42)
                  .fontColor($r('app.color.text_main'))
                  .placeholderColor($r('app.color.text_muted'))
                  .caretColor($r('app.color.accent_border'))
                  .selectedBackgroundColor($r('app.color.accent_soft_bg'))
                  .backgroundColor($r('app.color.input_background'))
                  .borderRadius(8)
                  .border({ width: 1, color: $r('app.color.input_border') })
                  .stateStyles({
                    focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                    normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
                  })
                  .onChange((val: string) => {
                    this.formLocalUrl = val;
                  })
              }
              .width('100%')

              Column({ space: 4 }) {
                Text('外网地址（选填，内网不可达时自动回退）')
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_secondary'))
                  .width('100%')
                TextInput({ placeholder: '例如 https://rss.example.com', text: this.formRemoteUrl })
                  .height(42)
                  .fontColor($r('app.color.text_main'))
                  .placeholderColor($r('app.color.text_muted'))
                  .caretColor($r('app.color.accent_border'))
                  .selectedBackgroundColor($r('app.color.accent_soft_bg'))
                  .backgroundColor($r('app.color.input_background'))
                  .borderRadius(8)
                  .border({ width: 1, color: $r('app.color.input_border') })
                  .stateStyles({
                    focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                    normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
                  })
                  .onChange((val: string) => {
                    this.formRemoteUrl = val;
                  })
              }
              .width('100%')

              Column({ space: 4 }) {
                Text('服务器备注名（选填）')
                  .fontSize(12)
                  .fontWeight(FontWeight.Medium)
                  .fontColor($r('app.color.text_secondary'))
                  .width('100%')
                TextInput({ placeholder: '例如 家里 NAS，留空则使用地址', text: this.formName })
                  .height(42)
                  .fontColor($r('app.color.text_main'))
                  .placeholderColor($r('app.color.text_muted'))
                  .caretColor($r('app.color.accent_border'))
                  .selectedBackgroundColor($r('app.color.accent_soft_bg'))
                  .backgroundColor($r('app.color.input_background'))
                  .borderRadius(8)
                  .border({ width: 1, color: $r('app.color.input_border') })
                  .stateStyles({
                    focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                    normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
                  })
                  .onChange((val: string) => {
                    this.formName = val;
                  })
              }
              .width('100%')

              Row({ space: 10 }) {
                Button(this.probeLoading ? '探测中...' : '测试连通')
                  .layoutWeight(1)
                  .height(42)
                  .backgroundColor($r('app.color.surface_subtle'))
                  .fontColor($r('app.color.text_main'))
                  .enabled(!this.probeLoading)
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    disabled: { .opacity(0.45) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    void this.runProbeOnly();
                  })
                Button(this.submitting ? '连接中...' : '保存并连接')
                  .layoutWeight(1)
                  .height(42)
                  .backgroundColor($r('app.color.accent_primary'))
                  .fontColor($r('app.color.on_accent_text'))
                  .enabled(!this.submitting)
                  .stateStyles({
                    pressed: { .opacity(0.75) },
                    disabled: { .opacity(0.45) },
                    normal: { .opacity(1) }
                  })
                  .onClick(() => {
                    void this.saveAndConnectProfile();
                  })
              }
              .width('100%')
            }
            .padding(12)
            .borderRadius(10)
            .backgroundColor($r('app.color.surface_secondary'))
          }

          if (this.probeStatus) {
            Text(this.probeStatus)
              .fontSize(12)
              .fontColor($r('app.color.accent_soft_text'))
              .width('100%')
          }
          if (this.controller.connectedUrl) {
            Text(`当前连通地址：${this.controller.connectedUrl}`)
              .fontSize(12)
              .fontColor($r('app.color.accent_soft_text'))
              .width('100%')
          } else if (this.controller.probing) {
            Text('正在探测内网与外网服务器地址...')
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
              .width('100%')
          }
          if (this.controller.authError) {
            Text(this.controller.authError)
              .fontSize(12)
              .fontColor($r('app.color.danger_text'))
              .width('100%')
          }
        }
        .width('100%')
        .padding(16)
        .borderRadius(14)
        .backgroundColor($r('app.color.surface_background'))

        // Credentials card
        if (this.controller.connectedUrl) {
          Column({ space: 12 }) {
            Text('账号登录')
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_main'))
              .width('100%')

            TextInput({ placeholder: '用户名', text: this.username })
              .height(44)
              .fontColor($r('app.color.text_main'))
              .placeholderColor($r('app.color.text_muted'))
              .caretColor($r('app.color.accent_border'))
              .selectedBackgroundColor($r('app.color.accent_soft_bg'))
              .backgroundColor($r('app.color.input_background'))
              .borderRadius(8)
              .border({ width: 1, color: $r('app.color.input_border') })
              .stateStyles({
                focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
              })
              .onChange((val: string) => {
                this.username = val;
              })

            TextInput({ placeholder: '密码', text: this.password })
              .type(InputType.Password)
              .height(44)
              .fontColor($r('app.color.text_main'))
              .placeholderColor($r('app.color.text_muted'))
              .caretColor($r('app.color.accent_border'))
              .selectedBackgroundColor($r('app.color.accent_soft_bg'))
              .backgroundColor($r('app.color.input_background'))
              .borderRadius(8)
              .border({ width: 1, color: $r('app.color.input_border') })
              .stateStyles({
                focused: { .border({ width: 1.5, color: $r('app.color.accent_border') }) },
                normal: { .border({ width: 1, color: $r('app.color.input_border') }) }
              })
              .onSubmit(() => {
                void this.submitLogin();
              })
              .onChange((val: string) => {
                this.password = val;
              })

            if (this.formError) {
              Text(this.formError)
                .fontSize(12)
                .fontColor($r('app.color.danger_text'))
                .width('100%')
            }

            Button(this.submitting ? '登录中...' : '登录并同步')
              .width('100%')
              .height(44)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .enabled(!this.submitting)
              .stateStyles({
                pressed: { .opacity(0.75) },
                disabled: { .opacity(0.45) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                void this.submitLogin();
              })
          }
          .width('100%')
          .padding(16)
          .borderRadius(14)
          .backgroundColor($r('app.color.surface_background'))
        } else if (this.formError) {
          Text(this.formError)
            .fontSize(12)
            .fontColor($r('app.color.danger_text'))
            .width('100%')
        }

        // Subtle diagnostics entry so users can view or copy redacted logs before signing in.
        Row({ space: 12 }) {
          Button('查看诊断日志')
            .type(ButtonType.Normal)
            .height(40)
            .fontSize(12)
            .padding({ left: 12, right: 12 })
            .borderRadius(8)
            .backgroundColor(Color.Transparent)
            .fontColor($r('app.color.text_muted'))
            .stateStyles({
              pressed: { .opacity(0.65) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.controller.refreshLogSize();
              this.logPreviewText = this.controller.getDiagnosticLogsText(400);
              this.logSheetOpen = true;
            })

          Button('复制日志')
            .type(ButtonType.Normal)
            .height(40)
            .fontSize(12)
            .padding({ left: 12, right: 12 })
            .borderRadius(8)
            .backgroundColor(Color.Transparent)
            .fontColor($r('app.color.text_muted'))
            .stateStyles({
              pressed: { .opacity(0.65) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.copyLogsToClipboard();
            })
        }
        .justifyContent(FlexAlign.Center)
        .margin({ top: 4 })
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
      .constraintSize({ maxWidth: 480 })
      .padding({
        left: Math.max(16, this.controller.leftCutoutVp),
        right: Math.max(16, this.controller.rightCutoutVp),
        top: this.controller.topAvoidVp + 8,
        bottom: Math.max(this.controller.bottomAvoidVp, this.controller.keyboardAvoidVp) + 32
      })
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.page_background'))
    .align(Alignment.Top)
  }
}
