import { LengthMetrics } from '@kit.ArkUI';
import {
  BlurStrategy,
  BottomBuilderParams,
  hdsMaterial,
  HdsNavigationIconOptions,
  HdsNavigationMenuItemOptions,
  HdsNavigationTitleBarOptions,
  ScrollEffectType
} from '@kit.UIDesignKit';

export function makeHdsMenuItem(
  icon: Resource,
  label: string,
  action: () => void,
  isEnabled: boolean = true
): HdsNavigationMenuItemOptions {
  const content: HdsNavigationIconOptions = {
    icon,
    label,
    isEnabled,
    action
  };
  const item: HdsNavigationMenuItemOptions = { content };
  return item;
}

/**
 * Builds HarmonyOS 7 native Immersive Light titleBar options for HdsNavigation / HdsNavDestination.
 * Leaves backIconStyle/menuStyle backgroundColor unset so the system renders liquid-glass buttons.
 */
export function buildImmersiveTitleBarOptions(
  mainTitle: string,
  subTitle: string,
  menuItems: Array<HdsNavigationMenuItemOptions>,
  bottomBuilder?: BottomBuilderParams
): HdsNavigationTitleBarOptions {
  return {
    avoidLayoutSafeArea: true,
    style: {
      scrollEffectOpts: {
        enableScrollEffect: true,
        scrollEffectType: ScrollEffectType.IMMERSIVE_GRADIENT_BLUR,
        blurEffectiveStartOffset: LengthMetrics.vp(0),
        blurEffectiveEndOffset: LengthMetrics.vp(16)
      },
      blurStrategy: BlurStrategy.ENABLE,
      thermoCtrl: false,
      systemMaterialEffect: {
        materialType: hdsMaterial.MaterialType.IMMERSIVE,
        materialLevel: hdsMaterial.MaterialLevel.EXQUISITE
      },
      originalStyle: {
        backgroundStyle: {
          backgroundColor: Color.Transparent,
          maskExtraHeight: 24,
          blurRadius: 0
        },
        contentStyle: {
          titleStyle: {
            mainTitleColor: $r('sys.color.font_primary'),
            subTitleColor: $r('sys.color.font_secondary')
          },
          backIconStyle: {
            iconColor: $r('sys.color.icon_primary')
          },
          menuStyle: {
            iconColor: $r('sys.color.icon_primary')
          }
        }
      },
      scrollEffectStyle: {
        backgroundStyle: {
          backgroundColor: $r('app.color.titlebar_glass'),
          maskExtraHeight: 36,
          blurRadius: 0
        },
        contentStyle: {
          titleStyle: {
            mainTitleColor: $r('sys.color.font_primary'),
            subTitleColor: $r('sys.color.font_secondary')
          },
          backIconStyle: {
            iconColor: $r('sys.color.icon_primary')
          },
          menuStyle: {
            iconColor: $r('sys.color.icon_primary')
          }
        }
      }
    },
    content: {
      title: subTitle.length > 0 ? { mainTitle, subTitle } : { mainTitle },
      menu: menuItems.length > 0 ? { value: menuItems, maxCount: 3 } : undefined,
      bottomBuilder
    }
  };
}
