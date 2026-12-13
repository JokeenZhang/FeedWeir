import { CircleIconButton, IconButtonMetrics } from './CircleIconButton';

export class PageHeaderMetrics {
  static readonly BACK_TITLE_GAP: number = 8;
  static readonly TITLE_TRAILING_GAP: number = 8;
}

@Builder
function emptyTrailing(): void {}

/**
 * Shared header row keeping consistent 8vp back-to-title spacing across tabs, subpages, and sheets.
 */
@ComponentV2
export struct PageHeader {
  @Param title: string = '';
  @Param subtitle: string = '';
  @Param titleSize: number = 20;
  @Param showBack: boolean = false;
  @Param backBgColor: ResourceColor = $r('app.color.surface_subtle');
  @Param backBorderColor: ResourceColor | undefined = undefined;
  @Event onBack: () => void = () => {};
  @Param hasTrailing: boolean = false;
  @BuilderParam trailingBuilder: () => void = emptyTrailing;

  build() {
    Row() {
      if (this.showBack) {
        CircleIconButton({
          symbol: $r('sys.symbol.chevron_left'),
          iconSize: IconButtonMetrics.BACK_GLYPH_SIZE,
          bgColor: this.backBgColor,
          borderStrokeColor: this.backBorderColor,
          label: '返回',
          onTap: () => {
            this.onBack();
          }
        })
      }

      Column({ space: 2 }) {
        Text(this.title)
          .fontSize(this.titleSize)
          .fontWeight(FontWeight.Bold)
          .fontColor($r('app.color.text_main'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        if (this.subtitle.length > 0) {
          Text(this.subtitle)
            .fontSize(12)
            .fontColor($r('app.color.text_muted'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .layoutWeight(1)
      .alignItems(HorizontalAlign.Start)
      .margin({
        left: this.showBack ? PageHeaderMetrics.BACK_TITLE_GAP : 0,
        right: this.hasTrailing ? PageHeaderMetrics.TITLE_TRAILING_GAP : 0
      })

      if (this.hasTrailing) {
        this.trailingBuilder()
      }
    }
    .width('100%')
    .alignItems(VerticalAlign.Center)
  }
}
