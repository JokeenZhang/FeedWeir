import { CircleIconButton, IconButtonMetrics } from '../components/CircleIconButton';
import { PageHeader } from '../components/PageHeader';
import { AppController } from '../state/AppController';

function formatTrackTime(ms: number): string {
  const totalSec = Math.max(0, Math.floor(ms / 1000));
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  const minStr = mins < 10 ? `0${mins}` : `${mins}`;
  const secStr = secs < 10 ? `0${secs}` : `${secs}`;
  return `${minStr}:${secStr}`;
}

/**
 * Full-featured podcast player rendered inside zero-size anchor .bindSheet across all screen sizes.
 */
@ComponentV2
export struct PodcastSheetContent {
  @Param @Require controller: AppController;
  @Event onClose: () => void = () => {};

  build() {
    if (this.controller.podcastPlayer.activeTrack) {
      Column({ space: 18 }) {
        PageHeader({
          title: '播客播放中',
          subtitle: this.controller.podcastPlayer.activeTrack.feedTitle,
          titleSize: 18
        })

        // Episode info card
        Row({ space: 14 }) {
          Column() {
            SymbolGlyph($r('sys.symbol.headphones'))
              .fontSize(26)
              .fontColor([$r('app.color.accent_soft_text')])
          }
          .width(56)
          .height(56)
          .borderRadius(14)
          .backgroundColor($r('app.color.accent_soft_bg'))
          .justifyContent(FlexAlign.Center)

          Column({ space: 4 }) {
            Text(this.controller.podcastPlayer.activeTrack.title)
              .fontSize(16)
              .fontWeight(FontWeight.Bold)
              .fontColor($r('app.color.text_main'))
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.controller.podcastPlayer.isBuffering ? '正在缓冲音频...' : '后台音频会话已激活')
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding(14)
        .borderRadius(14)
        .backgroundColor($r('app.color.surface_background'))
        .border({ width: 0.5, color: $r('app.color.card_border') })

        // Progress Slider & time readout
        Column({ space: 4 }) {
          Slider({
            value: this.controller.podcastPlayer.positionMs,
            min: 0,
            max: Math.max(1000, this.controller.podcastPlayer.durationMs),
            step: 1000
          })
            .width('100%')
            .trackColor($r('app.color.surface_subtle'))
            .selectedColor($r('app.color.accent_primary'))
            .blockColor($r('app.color.accent_primary'))
            .onChange((val: number, mode: SliderChangeMode) => {
              if (mode === SliderChangeMode.End) {
                void this.controller.podcastPlayer.seekTo(val);
              }
            })

          Row() {
            Text(formatTrackTime(this.controller.podcastPlayer.positionMs))
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
            Blank()
            Text(formatTrackTime(this.controller.podcastPlayer.durationMs))
              .fontSize(12)
              .fontColor($r('app.color.text_muted'))
          }
          .width('100%')
        }
        .width('100%')

        // Primary transport controls: speed, -15s, Play/Pause, +15s, stop
        Row({ space: 14 }) {
          Button(`${this.controller.podcastPlayer.playbackRate}x`)
            .type(ButtonType.Capsule)
            .fontSize(12)
            .height(40)
            .constraintSize({ minWidth: 52 })
            .padding({ left: 10, right: 10 })
            .backgroundColor($r('app.color.surface_subtle'))
            .fontColor($r('app.color.text_main'))
            .stateStyles({
              pressed: { .opacity(0.75) },
              normal: { .opacity(1) }
            })
            .onClick(() => {
              void this.controller.podcastPlayer.cycleSpeed();
            })

          CircleIconButton({
            symbol: $r('sys.symbol.gobackward_15'),
            iconSize: 22,
            btnSize: 44,
            bgColor: $r('app.color.surface_subtle'),
            label: '后退15秒',
            onTap: () => {
              void this.controller.podcastPlayer.seekBy(-15000);
            }
          })

          CircleIconButton({
            symbol: this.controller.podcastPlayer.isPlaying
              ? $r('sys.symbol.pause_fill')
              : $r('sys.symbol.play_fill'),
            iconSize: 24,
            btnSize: 56,
            bgColor: $r('app.color.accent_primary'),
            iconColor: $r('app.color.on_accent_text'),
            label: this.controller.podcastPlayer.isPlaying ? '暂停' : '播放',
            onTap: () => {
              void this.controller.podcastPlayer.togglePlay();
            }
          })

          CircleIconButton({
            symbol: $r('sys.symbol.goforward_15'),
            iconSize: 22,
            btnSize: 44,
            bgColor: $r('app.color.surface_subtle'),
            label: '前进15秒',
            onTap: () => {
              void this.controller.podcastPlayer.seekBy(15000);
            }
          })

          CircleIconButton({
            symbol: $r('sys.symbol.xmark'),
            iconSize: 18,
            btnSize: 40,
            bgColor: $r('app.color.danger_soft_bg'),
            iconColor: $r('app.color.danger_text'),
            label: '停止播客',
            onTap: () => {
              void this.controller.podcastPlayer.stop();
              this.onClose();
            }
          })
        }
        .width('100%')
        .justifyContent(FlexAlign.Center)
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .padding({ left: 20, right: 20, top: 12, bottom: this.controller.bottomAvoidVp + 24 })
    }
  }
}

/**
 * Compact floating podcast strip shown on 'md' / 'lg' multi-column layouts.
 */
@ComponentV2
export struct PodcastBar {
  @Param @Require controller: AppController;
  @Event onOpenSheet: () => void = () => {};

  build() {
    if (this.controller.podcastPlayer.activeTrack) {
      Row({ space: 10 }) {
        Row({ space: 10 }) {
          Column() {
            SymbolGlyph($r('sys.symbol.headphones'))
              .fontSize(18)
              .fontColor([$r('app.color.accent_soft_text')])
          }
          .width(36)
          .height(36)
          .borderRadius(10)
          .backgroundColor($r('app.color.accent_soft_bg'))
          .justifyContent(FlexAlign.Center)

          Column({ space: 2 }) {
            Text(this.controller.podcastPlayer.activeTrack.title)
              .fontSize(13)
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_main'))
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(
              `${this.controller.podcastPlayer.activeTrack.feedTitle} · ${formatTrackTime(this.controller.podcastPlayer.positionMs)} / ${formatTrackTime(this.controller.podcastPlayer.durationMs)}`
            )
              .fontSize(11)
              .fontColor($r('app.color.text_muted'))
              .maxLines(1)
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)
        }
        .layoutWeight(1)
        .onClick(() => {
          this.onOpenSheet();
        })

        CircleIconButton({
          symbol: this.controller.podcastPlayer.isPlaying
            ? $r('sys.symbol.pause_fill')
            : $r('sys.symbol.play_fill'),
          iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
          bgColor: $r('app.color.accent_primary'),
          iconColor: $r('app.color.on_accent_text'),
          label: this.controller.podcastPlayer.isPlaying ? '暂停播客' : '播放播客',
          onTap: () => {
            void this.controller.podcastPlayer.togglePlay();
          }
        })

        CircleIconButton({
          symbol: $r('sys.symbol.xmark'),
          iconSize: IconButtonMetrics.INLINE_GLYPH_SIZE,
          bgColor: $r('app.color.surface_subtle'),
          iconColor: $r('app.color.text_secondary'),
          label: '关闭播客',
          onTap: () => {
            void this.controller.podcastPlayer.stop();
          }
        })
      }
      .width('100%')
      .padding({
        left: Math.max(14, this.controller.leftCutoutVp),
        right: Math.max(14, this.controller.rightCutoutVp),
        top: 8,
        bottom: Math.max(8, this.controller.bottomAvoidVp)
      })
      .backgroundColor($r('app.color.capsule_bg'))
      .backdropBlur(20)
      .border({ width: { top: 0.5 }, color: $r('app.color.capsule_border') })
    }
  }
}
