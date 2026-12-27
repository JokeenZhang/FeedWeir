import { Folder, Tag } from '../model/Types';
import { AppController } from '../state/AppController';
import { PageHeader } from './PageHeader';

@ComponentV2
export struct FolderTagManageSheet {
  @Param @Require controller: AppController;
  @Local private newFolderName: string = '';
  @Local private newTagName: string = '';
  @Local private managingBusy: boolean = false;

  build() {
    Scroll() {
      Column({ space: 14 }) {
        PageHeader({
          title: '管理文件夹与标签',
          subtitle: '新建或删除订阅分组与文章标签',
          titleSize: 18,
          showBack: false,
          hasTrailing: false
        })

        Column({ space: 8 }) {
          Text('新建文件夹')
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_secondary'))
          Row({ space: 8 }) {
            TextInput({ placeholder: '输入文件夹名称', text: this.newFolderName })
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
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
                this.newFolderName = v;
              })
            Button('添加', { type: ButtonType.Normal })
              .height(40)
              .borderRadius(10)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .enabled(!this.managingBusy && this.newFolderName.trim().length > 0)
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                const name = this.newFolderName.trim();
                if (!name) {
                  return;
                }
                this.managingBusy = true;
                void this.controller.createFolder(name).then((created) => {
                  if (created) {
                    this.newFolderName = '';
                  }
                }).finally(() => {
                  this.managingBusy = false;
                });
              })
          }
          .width('100%')

          ForEach(this.controller.folders, (folder: Folder) => {
            Row() {
              Text(folder.name)
                .fontSize(14)
                .fontColor($r('app.color.text_main'))
                .layoutWeight(1)
              Button('删除', { type: ButtonType.Normal })
                .height(34)
                .fontSize(12)
                .borderRadius(8)
                .backgroundColor($r('app.color.danger_soft_bg'))
                .fontColor($r('app.color.danger_text'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.getUIContext().showAlertDialog({
                    title: '确认删除文件夹？',
                    message: `删除「${folder.name}」后，其下的订阅源将变为未分类。`,
                    autoCancel: true,
                    alignment: DialogAlignment.Center,
                    primaryButton: {
                      value: '取消',
                      action: () => {}
                    },
                    secondaryButton: {
                      value: '删除',
                      fontColor: $r('app.color.danger_text'),
                      action: () => {
                        void this.controller.deleteFolder(folder.id);
                      }
                    }
                  });
                })
            }
            .width('100%')
          }, (folder: Folder) => `mgr_fld_${folder.id}`)
        }
        .width('100%')
        .padding(12)
        .borderRadius(12)
        .backgroundColor($r('app.color.surface_background'))

        Column({ space: 8 }) {
          Text('新建标签')
            .fontSize(13)
            .fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_secondary'))
          Row({ space: 8 }) {
            TextInput({ placeholder: '输入标签名称', text: this.newTagName })
              .layoutWeight(1)
              .height(40)
              .fontSize(14)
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
                this.newTagName = v;
              })
            Button('添加', { type: ButtonType.Normal })
              .height(40)
              .borderRadius(10)
              .backgroundColor($r('app.color.accent_primary'))
              .fontColor($r('app.color.on_accent_text'))
              .enabled(!this.managingBusy && this.newTagName.trim().length > 0)
              .stateStyles({
                pressed: { .opacity(0.75) },
                normal: { .opacity(1) }
              })
              .onClick(() => {
                const name = this.newTagName.trim();
                if (!name) {
                  return;
                }
                this.managingBusy = true;
                void this.controller.createTag(name).then((created) => {
                  if (created) {
                    this.newTagName = '';
                  }
                }).finally(() => {
                  this.managingBusy = false;
                });
              })
          }
          .width('100%')

          ForEach(this.controller.tags, (tag: Tag) => {
            Row() {
              Text(`# ${tag.name}`)
                .fontSize(14)
                .fontColor($r('app.color.text_main'))
                .layoutWeight(1)
              Button('删除', { type: ButtonType.Normal })
                .height(34)
                .fontSize(12)
                .borderRadius(8)
                .backgroundColor($r('app.color.danger_soft_bg'))
                .fontColor($r('app.color.danger_text'))
                .stateStyles({
                  pressed: { .opacity(0.75) },
                  normal: { .opacity(1) }
                })
                .onClick(() => {
                  this.getUIContext().showAlertDialog({
                    title: '确认删除标签？',
                    message: `确认删除标签「# ${tag.name}」？文章不会被删除。`,
                    autoCancel: true,
                    alignment: DialogAlignment.Center,
                    primaryButton: {
                      value: '取消',
                      action: () => {}
                    },
                    secondaryButton: {
                      value: '删除',
                      fontColor: $r('app.color.danger_text'),
                      action: () => {
                        void this.controller.deleteTag(tag.id);
                      }
                    }
                  });
                })
            }
            .width('100%')
          }, (tag: Tag) => `mgr_tag_${tag.id}`)
        }
        .width('100%')
        .padding(12)
        .borderRadius(12)
        .backgroundColor($r('app.color.surface_background'))
      }
      .padding({ left: 16, right: 16, bottom: this.controller.bottomAvoidVp + 24 })
    }
    .width('100%')
    .constraintSize({ maxHeight: '85%' })
    .align(Alignment.TopStart)
  }
}
