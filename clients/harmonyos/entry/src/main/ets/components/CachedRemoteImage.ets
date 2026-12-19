import { AppController } from '../state/AppController';

/**
 * Displays authenticated/cached remote images via MediaCache with zero broken-image placeholders.
 * If fallbackText is provided (for feed favicons), renders a tinted initial badge when missing/failed.
 */
@ComponentV2
export struct CachedRemoteImage {
  @Param @Require controller: AppController;
  @Param rawUrl: string = '';
  @Param refererUrl: string = '';
  @Param imgWidth: number = 24;
  @Param imgHeight: number = 24;
  @Param radius: number = 6;
  @Param fallbackText: string = '';

  @Local private localUri: string = '';
  @Local private failed: boolean = false;
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.startLoad();
  }

  @Monitor('rawUrl', 'controller.mediaRetrySeq')
  onRawUrlChanged(): void {
    this.startLoad();
  }

  private startLoad(): void {
    const seq = ++this.loadSeq;
    this.failed = false;
    const trimmed = (this.rawUrl ?? '').trim();
    if (!trimmed) {
      this.localUri = '';
      this.failed = true;
      return;
    }
    void this.controller.resolveCachedImageUri(trimmed, this.refererUrl).then((uri: string) => {
      if (seq !== this.loadSeq) {
        return;
      }
      if (uri) {
        this.localUri = uri;
        this.failed = false;
      } else {
        this.localUri = '';
        this.failed = true;
      }
    });
  }

  private badgeChar(): string {
    const clean = (this.fallbackText ?? '').trim();
    if (!clean) {
      return 'F';
    }
    return clean.substring(0, 1).toUpperCase();
  }

  build() {
    if (this.localUri && !this.failed) {
      Image(this.localUri)
        .width(this.imgWidth)
        .height(this.imgHeight)
        .borderRadius(this.radius)
        .objectFit(ImageFit.Cover)
        .backgroundColor($r('app.color.surface_subtle'))
        .onError(() => {
          this.failed = true;
          this.localUri = '';
        })
    } else if (this.fallbackText.length > 0) {
      Column() {
        Text(this.badgeChar())
          .fontSize(Math.max(10, Math.round(this.imgHeight * 0.5)))
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.accent_soft_text'))
      }
      .width(this.imgWidth)
      .height(this.imgHeight)
      .borderRadius(this.radius)
      .backgroundColor($r('app.color.accent_soft_bg'))
      .justifyContent(FlexAlign.Center)
    }
  }
}
