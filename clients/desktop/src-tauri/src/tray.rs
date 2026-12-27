use crate::AppState;
use std::sync::atomic::Ordering;
use tauri::menu::{MenuBuilder, MenuItemBuilder, PredefinedMenuItem, SubmenuBuilder};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{App, AppHandle, Manager};

pub(crate) const TRAY_ID: &str = "feedweir-tray";

pub(crate) fn show_main_window(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.show();
        let _ = win.unminimize();
        let _ = win.set_focus();
    }
}

pub(crate) fn setup_app_menu_and_tray(app: &mut App) -> tauri::Result<()> {
            let handle = app.handle();
            let menu_settings = MenuItemBuilder::with_id("menu-settings", "设置…")
                .accelerator("CmdOrCtrl+,")
                .build(handle)?;
            let menu_refresh = MenuItemBuilder::with_id("menu-refresh", "刷新订阅")
                .accelerator("CmdOrCtrl+R")
                .build(handle)?;
            let menu_quit = MenuItemBuilder::with_id("menu-quit", "退出讯堰")
                .accelerator("CmdOrCtrl+Q")
                .build(handle)?;

            let app_submenu = SubmenuBuilder::new(handle, "讯堰")
                .item(&menu_settings)
                .separator()
                .item(&PredefinedMenuItem::hide(handle, None)?)
                .item(&PredefinedMenuItem::hide_others(handle, None)?)
                .item(&PredefinedMenuItem::show_all(handle, None)?)
                .separator()
                .item(&menu_quit)
                .build()?;
            let edit_submenu = SubmenuBuilder::new(handle, "编辑")
                .item(&PredefinedMenuItem::undo(handle, None)?)
                .item(&PredefinedMenuItem::redo(handle, None)?)
                .separator()
                .item(&PredefinedMenuItem::cut(handle, None)?)
                .item(&PredefinedMenuItem::copy(handle, None)?)
                .item(&PredefinedMenuItem::paste(handle, None)?)
                .item(&PredefinedMenuItem::select_all(handle, None)?)
                .build()?;
            let view_submenu = SubmenuBuilder::new(handle, "视图")
                .item(&menu_refresh)
                .separator()
                .item(&PredefinedMenuItem::fullscreen(handle, None)?)
                .build()?;
            let window_submenu = SubmenuBuilder::new(handle, "窗口")
                .item(&PredefinedMenuItem::minimize(handle, None)?)
                .item(&PredefinedMenuItem::close_window(handle, None)?)
                .build()?;
            let app_menu = MenuBuilder::new(handle)
                .items(&[&app_submenu, &edit_submenu, &view_submenu, &window_submenu])
                .build()?;
            app.set_menu(app_menu)?;
            app.on_menu_event(|app_handle, event| match event.id().as_ref() {
                "menu-settings" => {
                    show_main_window(app_handle);
                    if let Some(win) = app_handle.get_webview_window("main") {
                        let _ = win.eval(
                            "window.dispatchEvent(new CustomEvent('feedweir-desktop-cmd',{detail:'open-settings'}))",
                        );
                    }
                }
                "menu-refresh" => {
                    if let Some(win) = app_handle.get_webview_window("main") {
                        let _ = win.eval(
                            "window.dispatchEvent(new CustomEvent('feedweir-desktop-cmd',{detail:'refresh-all'}))",
                        );
                    }
                }
                "menu-quit" => {
                    app_handle.state::<AppState>().quitting.store(true, Ordering::SeqCst);
                    app_handle.exit(0);
                }
                _ => {}
            });

            let show_item = MenuItemBuilder::with_id("show", "显示主窗口").build(handle)?;
            let hide_item = MenuItemBuilder::with_id("hide", "隐藏到托盘").build(handle)?;
            let quit_item = MenuItemBuilder::with_id("quit", "退出讯堰").build(handle)?;
            let tray_menu = MenuBuilder::new(handle)
                .items(&[&show_item, &hide_item])
                .separator()
                .item(&quit_item)
                .build()?;

            let mut tray_builder = TrayIconBuilder::with_id(TRAY_ID)
                .menu(&tray_menu)
                .tooltip("讯堰 FeedWeir")
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id().as_ref() {
                    "show" => show_main_window(app),
                    "hide" => {
                        if let Some(win) = app.get_webview_window("main") {
                            let _ = win.hide();
                        }
                    }
                    "quit" => {
                        app.state::<AppState>().quitting.store(true, Ordering::SeqCst);
                        app.exit(0);
                    }
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click {
                        button: MouseButton::Left,
                        button_state: MouseButtonState::Up,
                        ..
                    } = event
                    {
                        show_main_window(tray.app_handle());
                    }
                });

            if let Some(icon) = app.default_window_icon().cloned() {
                tray_builder = tray_builder.icon(icon);
            }
            tray_builder.build(app)?;

            Ok(())

}
