/**
 * GPU-resident 4-step progressive backdrop blur overlay for API 26 scrolling headers.
 * Prevents RenderService fling blur drop-out while keeping touch pass-through.
 */
@ComponentV2
export struct HeaderGradientBlurOverlay {
  @Param headerHeight: number = 0;
  @Param active: boolean = true;
  @Param suppressed: boolean = false;

  private bandHeight(delta: number): number {
    return Math.max(0, this.headerHeight + delta);
  }

  build() {
    if (this.headerHeight > 0) {
      Stack({ alignContent: Alignment.Top }) {
        Column()
          .width('100%')
          .height(this.bandHeight(16))
          .backdropBlur(2, undefined, { disableSystemAdaptation: true })
          .linearGradient({
            direction: GradientDirection.Bottom,
            colors: [
              [$r('app.color.header_veil_top'), 0.0],
              [$r('app.color.header_veil_mid'), 0.62],
              [$r('app.color.header_veil_clear'), 1.0]
            ]
          })
          .animation(null)
          .opacity(this.active && !this.suppressed ? 1 : 0)
          .animation({ duration: 120, curve: Curve.EaseOut })
          .hitTestBehavior(HitTestMode.None)

        Column()
          .width('100%')
          .height(this.bandHeight(0))
          .backdropBlur(5, undefined, { disableSystemAdaptation: true })
          .hitTestBehavior(HitTestMode.None)

        if (this.bandHeight(-18) > 0) {
          Column()
            .width('100%')
            .height(this.bandHeight(-18))
            .backdropBlur(9, undefined, { disableSystemAdaptation: true })
            .hitTestBehavior(HitTestMode.None)
        }

        if (this.bandHeight(-42) > 0) {
          Column()
            .width('100%')
            .height(this.bandHeight(-42))
            .backdropBlur(14, undefined, { disableSystemAdaptation: true })
            .hitTestBehavior(HitTestMode.None)
        }
      }
      .width('100%')
      .height(this.bandHeight(16))
      .animation(null)
      .opacity(this.suppressed ? 0 : 1)
      .hitTestBehavior(HitTestMode.None)
      .accessibilityLevel('no-hide-descendants')
    }
  }
}
