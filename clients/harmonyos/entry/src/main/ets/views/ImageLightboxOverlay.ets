import { AppController } from '../state/AppController';

@ComponentV2
export struct ImageLightboxOverlay {
  @Param @Require controller: AppController;

  @Local zoomScale: number = 1.0;

  @Monitor('controller.lightboxVisible', 'controller.lightboxIndex')
  onLightboxChange(): void {
    this.zoomScale = 1.0;
  }

  build() {
    if (this.controller.lightboxVisible && this.controller.lightboxImages.length > 0) {
      Stack({ alignContent: Alignment.TopEnd }) {
        Swiper() {
          ForEach(this.controller.lightboxImages, (imgUri: string) => {
            Column() {
              Image(imgUri)
                .width('100%')
                .height('100%')
                .objectFit(ImageFit.Contain)
                .scale({ x: this.zoomScale, y: this.zoomScale })
                .gesture(
                  PinchGesture({ fingers: 2 })
                    .onActionUpdate((event: GestureEvent) => {
                      const nextScale = Math.max(1.0, Math.min(4.0, event.scale));
                      this.zoomScale = nextScale;
                    })
                )
                .onClick(() => {
                  this.zoomScale = this.zoomScale > 1.2 ? 1.0 : 2.0;
                })
            }
            .width('100%')
            .height('100%')
            .justifyContent(FlexAlign.Center)
          }, (imgUri: string, idx: number) => `${idx}_${imgUri}`)
        }
        .index(this.controller.lightboxIndex)
        .indicator(this.controller.lightboxImages.length > 1)
        .loop(false)
        .width('100%')
        .height('100%')
        .onChange((idx: number) => {
          this.controller.lightboxIndex = idx;
          this.zoomScale = 1.0;
        })

        Row({ space: 10 }) {
          if (this.controller.lightboxImages.length > 1) {
            Text(`${this.controller.lightboxIndex + 1} / ${this.controller.lightboxImages.length}`)
              .fontSize(13)
              .fontColor($r('app.color.on_accent_text'))
              .backgroundColor($r('app.color.lightbox_btn_bg'))
              .padding({ left: 10, right: 10, top: 8, bottom: 8 })
              .borderRadius(14)
          }

          Button('关闭')
            .type(ButtonType.Normal)
            .fontSize(13)
            .height(40)
            .padding({ left: 14, right: 14 })
            .borderRadius(20)
            .backgroundColor($r('app.color.lightbox_btn_bg'))
            .fontColor($r('app.color.on_accent_text'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              this.controller.closeLightbox();
            })
        }
        .margin({ top: this.controller.topAvoidVp + 12, right: 16 })
      }
      .width('100%')
      .height('100%')
      .backgroundColor($r('app.color.lightbox_bg'))
    }
  }
}
