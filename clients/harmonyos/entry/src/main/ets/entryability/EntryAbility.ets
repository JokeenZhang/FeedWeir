import { AbilityConstant, Configuration, ConfigurationConstant, UIAbility, Want } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { UIContext, window } from '@kit.ArkUI';
import { appController } from '../state/AppController';
import { appLogger } from '../utils/AppLogger';

const DOMAIN = 0x0000;
const TAG = 'FeedWeirEntryAbility';

export default class EntryAbility extends UIAbility {
  private mainWindow: window.Window | null = null;
  private resizeCallback: ((size: window.Size) => void) | null = null;
  private avoidAreaCallback: ((data: window.AvoidAreaOptions) => void) | null = null;
  private sysBarSeq: number = 0;

  onCreate(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    appLogger.init(this.context);
    appLogger.info(TAG, `onCreate action=${want.action ?? ''} reason=${launchParam.launchReason}`);
    appController.isDarkMode =
      this.context.config.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK;
    appController.handleIncomingWant(want);
    void appController.init(this.context);
  }

  onNewWant(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    hilog.info(DOMAIN, TAG, 'EntryAbility onNewWant action=%{public}s reason=%{public}d',
      want.action ?? '', launchParam.launchReason);
    appController.handleIncomingWant(want);
  }

  onConfigurationUpdate(newConfig: Configuration): void {
    const isDark = newConfig.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK;
    appController.isDarkMode = isDark;
    void this.syncSystemBar(isDark);
  }

  onWindowStageCreate(windowStage: window.WindowStage): void {
    windowStage.loadContent('pages/Index', (err) => {
      if (err.code) {
        hilog.error(DOMAIN, TAG, 'Failed to load pages/Index code=%{public}d msg=%{public}s',
          err.code, err.message);
        return;
      }
      void this.setupWindowImmersiveAndObservers(windowStage);
    });
  }

  private async syncSystemBar(isDark: boolean): Promise<void> {
    const win = this.mainWindow;
    if (!win) {
      return;
    }
    const seq = ++this.sysBarSeq;
    try {
      const props: window.SystemBarProperties = {
        statusBarColor: '#00000000',
        navigationBarColor: '#00000000',
        statusBarContentColor: isDark ? '#FFFFFFFF' : '#FF0F172A',
        navigationBarContentColor: isDark ? '#FFFFFFFF' : '#FF0F172A',
        isStatusBarLightIcon: isDark,
        isNavigationBarLightIcon: isDark
      };
      await win.setWindowSystemBarProperties(props);
      if (seq !== this.sysBarSeq) {
        return;
      }
    } catch (err) {
      hilog.warn(DOMAIN, TAG, 'syncSystemBar error: %{public}s', String(err));
    }
  }

  private refreshAvoidAreas(win: window.Window, uiCtx: UIContext): void {
    try {
      const sys = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_SYSTEM);
      const cutout = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_CUTOUT);
      const nav = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_NAVIGATION_INDICATOR);
      const kb = win.getWindowAvoidArea(window.AvoidAreaType.TYPE_KEYBOARD);

      const topVp = Math.max(
        uiCtx.px2vp(sys.topRect.height),
        uiCtx.px2vp(cutout.topRect.height)
      );
      const bottomVp = Math.max(
        uiCtx.px2vp(nav.bottomRect.height),
        uiCtx.px2vp(sys.bottomRect.height),
        uiCtx.px2vp(cutout.bottomRect.height)
      );
      const keyboardVp = uiCtx.px2vp(kb.bottomRect.height);
      const leftVp = Math.max(
        uiCtx.px2vp(sys.leftRect.width),
        uiCtx.px2vp(cutout.leftRect.width)
      );
      const rightVp = Math.max(
        uiCtx.px2vp(sys.rightRect.width),
        uiCtx.px2vp(cutout.rightRect.width)
      );
      appController.updateAvoidAreas(topVp, bottomVp, keyboardVp, leftVp, rightVp);
    } catch (err) {
      hilog.warn(DOMAIN, TAG, 'refreshAvoidAreas error: %{public}s', String(err));
    }
  }

  private async setupWindowImmersiveAndObservers(windowStage: window.WindowStage): Promise<void> {
    try {
      const win = await windowStage.getMainWindow();
      this.mainWindow = win;
      await win.setWindowLayoutFullScreen(true);
      await this.syncSystemBar(appController.isDarkMode);

      const uiCtx = win.getUIContext();
      const props = win.getWindowProperties();
      appController.updateBreakpointByWidthVp(uiCtx.px2vp(props.windowRect.width));
      this.refreshAvoidAreas(win, uiCtx);

      const resizeCb = (size: window.Size) => {
        appController.updateBreakpointByWidthVp(uiCtx.px2vp(size.width));
        this.refreshAvoidAreas(win, uiCtx);
      };
      this.resizeCallback = resizeCb;
      win.on('windowSizeChange', resizeCb);

      const avoidCb = () => {
        this.refreshAvoidAreas(win, uiCtx);
      };
      this.avoidAreaCallback = avoidCb;
      win.on('avoidAreaChange', avoidCb);
    } catch (err) {
      hilog.warn(DOMAIN, TAG, 'setupWindowImmersiveAndObservers error: %{public}s', String(err));
    }
  }

  onWindowStageDestroy(): void {
    if (this.mainWindow) {
      if (this.resizeCallback) {
        try {
          this.mainWindow.off('windowSizeChange', this.resizeCallback);
        } catch {
          // ignore off failure
        }
      }
      if (this.avoidAreaCallback) {
        try {
          this.mainWindow.off('avoidAreaChange', this.avoidAreaCallback);
        } catch {
          // ignore off failure
        }
      }
    }
    this.resizeCallback = null;
    this.avoidAreaCallback = null;
    this.mainWindow = null;
  }

  async onDestroy(): Promise<void> {
    await appController.destroy();
  }
}
