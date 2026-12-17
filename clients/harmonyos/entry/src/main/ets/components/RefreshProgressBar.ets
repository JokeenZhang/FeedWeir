import { AppController } from '../state/AppController';

@ComponentV2
export struct RefreshProgressBar {
  @Param @Require controller: AppController;
  @Param topOffsetVp: number = 0;

  private resolvedTotal(): number {
    return this.controller.refreshTotal > 0 ? this.controller.refreshTotal : 100;
  }

  private resolvedValue(): number {
    if (this.controller.refreshTotal <= 0) {
      return 35;
    }
    return Math.min(this.controller.refreshTotal, Math.max(1, this.controller.refreshCompleted));
  }

  build() {
    if (this.controller.refreshRunning) {
      Column({ space: 4 }) {
        Progress({
          value: this.resolvedValue(),
          total: this.resolvedTotal(),
          type: ProgressType.Linear
        })
          .width('100%')
          .height(3)
          .color($r('app.color.accent_primary'))
          .backgroundColor($r('app.color.accent_soft_bg'))

        if (this.controller.refreshLabel) {
          Row({ space: 6 }) {
            LoadingProgress()
              .width(12)
              .height(12)
              .color($r('app.color.accent_soft_text'))
            Text(this.controller.refreshLabel)
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_secondary'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .padding({ left: 10, right: 10, top: 4, bottom: 4 })
          .borderRadius(12)
          .backgroundColor($r('app.color.capsule_bg'))
          .border({ width: 0.5, color: $r('app.color.capsule_border') })
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Center)
      .margin({ top: this.topOffsetVp })
      .hitTestBehavior(HitTestMode.None)
      .accessibilityLevel('no-hide-descendants')
    }
  }
}
