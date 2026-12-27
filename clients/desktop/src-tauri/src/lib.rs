mod commands;
mod config;
mod deep_link;
mod http_bridge;
mod logger;
mod media_cache;
mod tray;

use config::{config_file_path, ActiveConnection};
use deep_link::{dispatch_or_queue_deep_link, sanitize_deep_link_url};
use logger::{DesktopLogger, LOG_MAX_BACKUPS, LOG_MAX_BYTES};
use media_cache::{
    handle_media_protocol, schedule_media_cache_prune, CachedMediaPayload, MEDIA_CONCURRENCY_LIMIT,
};
use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::Duration;
use tauri::Manager;
use tokio::sync::{broadcast, Semaphore};
use tray::{setup_app_menu_and_tray, show_main_window};

pub use config::{is_safe_external_url, normalize_server_url, DesktopConfig, ServerProfile};
pub use http_bridge::{
    is_valid_api_relative_path, DesktopHttpRequest, DesktopHttpResponse, ProbeResult,
    UploadFilePayload,
};
pub use media_cache::is_valid_media_request_path;

#[derive(Clone)]
struct AppState {
    connection: Arc<RwLock<ActiveConnection>>,
    client: reqwest::Client,
    cache_dir: PathBuf,
    logger: DesktopLogger,
    media_sem: Arc<Semaphore>,
    media_inflight: Arc<Mutex<HashMap<String, broadcast::Sender<Result<CachedMediaPayload, String>>>>>,
    close_to_tray: Arc<AtomicBool>,
    quitting: Arc<AtomicBool>,
    pending_deep_link: Arc<Mutex<Option<String>>>,
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let client = reqwest::Client::builder()
        .connect_timeout(Duration::from_secs(5))
        .build()
        .expect("build reqwest client");

    tauri::Builder::default()
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_opener::init())
        .register_asynchronous_uri_scheme_protocol("feedweir-media", |ctx, req, responder| {
            handle_media_protocol(ctx.app_handle(), req, responder);
        })
        .setup(move |app| {
            let cache_dir = app
                .path()
                .app_cache_dir()
                .unwrap_or_else(|_| std::env::temp_dir().join("feedweir-desktop"))
                .join("media_cache");
            let _ = std::fs::create_dir_all(&cache_dir);
            schedule_media_cache_prune(cache_dir.clone());

            let log_dir = app
                .path()
                .app_log_dir()
                .unwrap_or_else(|_| std::env::temp_dir().join("feedweir-desktop-logs"));
            let logger = DesktopLogger::new(log_dir, LOG_MAX_BYTES, LOG_MAX_BACKUPS);
            logger.log("info", "app", "FeedWeir desktop client started");

            let initial_close_to_tray = config_file_path(app.handle())
                .ok()
                .and_then(|p| std::fs::read_to_string(p).ok())
                .and_then(|raw| serde_json::from_str::<DesktopConfig>(&raw).ok())
                .map(|c| c.close_to_tray)
                .unwrap_or(true);

            let initial_deep_link = std::env::args()
                .skip(1)
                .find_map(|arg| sanitize_deep_link_url(&arg));

            app.manage(AppState {
                connection: Arc::new(RwLock::new(ActiveConnection::default())),
                client: client.clone(),
                cache_dir,
                logger,
                media_sem: Arc::new(Semaphore::new(MEDIA_CONCURRENCY_LIMIT)),
                media_inflight: Arc::new(Mutex::new(HashMap::new())),
                close_to_tray: Arc::new(AtomicBool::new(initial_close_to_tray)),
                quitting: Arc::new(AtomicBool::new(false)),
                pending_deep_link: Arc::new(Mutex::new(initial_deep_link)),
            });

            setup_app_menu_and_tray(app)?;
            Ok(())
        })
        .on_window_event(|window, event| {
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                if window.label() == "main" {
                    let state = window.state::<AppState>();
                    if !state.quitting.load(Ordering::SeqCst)
                        && state.close_to_tray.load(Ordering::Relaxed)
                    {
                        api.prevent_close();
                        let _ = window.hide();
                    }
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            config::load_desktop_config,
            config::save_desktop_config,
            config::set_active_connection,
            http_bridge::desktop_probe_server,
            http_bridge::desktop_http_request,
            commands::desktop_download_file,
            commands::desktop_open_external,
            commands::desktop_set_badge,
            commands::desktop_is_fullscreen,
            commands::desktop_get_app_version,
            commands::desktop_set_theme,
            commands::desktop_read_logs,
            commands::desktop_save_text_file,
            deep_link::desktop_take_pending_deep_link,
        ])
        .build(tauri::generate_context!())
        .expect("error while building FeedWeir desktop application")
        .run(|app_handle, event| match event {
            #[cfg(any(target_os = "macos", target_os = "ios"))]
            tauri::RunEvent::Opened { urls } => {
                for u in urls {
                    dispatch_or_queue_deep_link(app_handle, u.as_str());
                }
            }
            #[cfg(target_os = "macos")]
            tauri::RunEvent::Reopen {
                has_visible_windows, ..
            } => {
                if !has_visible_windows {
                    show_main_window(app_handle);
                }
            }
            tauri::RunEvent::ExitRequested { .. } => {
                app_handle.state::<AppState>().quitting.store(true, Ordering::SeqCst);
            }
            _ => {}
        });
}
