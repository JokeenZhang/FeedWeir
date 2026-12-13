@ComponentV2
export struct SplashOverlay {
  build() {
    Stack({ alignContent: Alignment.Center }) {
      Image($r('app.media.start_window_icon'))
        .width(192)
        .height(192)
        .objectFit(ImageFit.Contain)

      Column({ space: 4 }) {
        Text('讯堰 FeedWeir')
          .fontSize(15)
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.text_muted'))
      }
      .width('100%')
      .height('100%')
      .justifyContent(FlexAlign.End)
      .alignItems(HorizontalAlign.Center)
      .padding({ bottom: 56 })
      .hitTestBehavior(HitTestMode.None)
    }
    .width('100%')
    .height('100%')
    .backgroundColor($r('app.color.start_window_background'))
    .transition(
      TransitionEffect.asymmetric(
        TransitionEffect.IDENTITY,
        TransitionEffect.OPACITY.animation({ duration: 220, curve: Curve.EaseOut })
      )
    )
  }
}
