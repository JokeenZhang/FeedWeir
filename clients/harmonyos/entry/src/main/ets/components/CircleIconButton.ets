export class IconButtonMetrics {
  static readonly BUTTON_SIZE: number = 40;
  static readonly GLYPH_SIZE: number = 20;
  static readonly INLINE_GLYPH_SIZE: number = 18;
  static readonly BACK_GLYPH_SIZE: number = 24;
}

@Builder
function emptyMenu(): void {}

/**
 * Unified 40vp+ circular symbol button for HDS toolbars and floating capsules.
 * Draws circle background & border on inner Stack so ButtonType.Circle never degrades.
 */
@ComponentV2
export struct CircleIconButton {
  @Param @Require symbol: Resource;
  @Param iconSize: number = IconButtonMetrics.GLYPH_SIZE;
  @Param btnSize: number = IconButtonMetrics.BUTTON_SIZE;
  @Param iconColor: ResourceColor = $r('app.color.text_main');
  @Param bgColor: ResourceColor = $r('app.color.surface_subtle');
  @Param borderStrokeColor: ResourceColor | undefined = undefined;
  @Param enabledBtn: boolean = true;
  @Param label: string = '';
  @Param hasMenu: boolean = false;
  @BuilderParam menuBuilder: () => void = emptyMenu;
  @Event onTap: () => void = () => {};

  @Builder
  private iconVisual() {
    Stack({ alignContent: Alignment.Center }) {
      SymbolGlyph(this.symbol)
        .fontSize(this.iconSize)
        .fontColor([this.iconColor])
    }
    .width(Math.max(40, this.btnSize))
    .height(Math.max(40, this.btnSize))
    .borderRadius(Math.max(40, this.btnSize) / 2)
    .backgroundColor(this.bgColor)
    .border(this.borderStrokeColor !== undefined ? { width: 0.5, color: this.borderStrokeColor } : { width: 0 })
  }

  build() {
    if (this.hasMenu) {
      Button({ type: ButtonType.Circle }) {
        this.iconVisual()
      }
      .width(Math.max(40, this.btnSize))
      .height(Math.max(40, this.btnSize))
      .borderRadius(Math.max(40, this.btnSize) / 2)
      .backgroundColor(Color.Transparent)
      .enabled(this.enabledBtn)
      .opacity(this.enabledBtn ? 1 : 0.4)
      .accessibilityText(this.label)
      .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.94 })
      .stateStyles({
        pressed: { .opacity(0.72) },
        normal: { .opacity(this.enabledBtn ? 1 : 0.4) }
      })
      .bindMenu(this.menuBuilder)
    } else {
      Button({ type: ButtonType.Circle }) {
        this.iconVisual()
      }
      .width(Math.max(40, this.btnSize))
      .height(Math.max(40, this.btnSize))
      .borderRadius(Math.max(40, this.btnSize) / 2)
      .backgroundColor(Color.Transparent)
      .enabled(this.enabledBtn)
      .opacity(this.enabledBtn ? 1 : 0.4)
      .accessibilityText(this.label)
      .clickEffect({ level: ClickEffectLevel.LIGHT, scale: 0.94 })
      .stateStyles({
        pressed: { .opacity(0.72) },
        normal: { .opacity(this.enabledBtn ? 1 : 0.4) }
      })
      .onClick(() => {
        this.onTap();
      })
    }
  }
}
