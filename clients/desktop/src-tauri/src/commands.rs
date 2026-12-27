use crate::config::{is_safe_external_url, read_connection_snapshot, write_user_file_atomic};
use crate::http_bridge::is_valid_api_relative_path;
use crate::media_cache::CACHE_TMP_SEQ;
use crate::tray::TRAY_ID;
use crate::AppState;
use reqwest::header::AUTHORIZATION;
use std::path::{Path, PathBuf};
use std::sync::atomic::Ordering;
use std::time::Duration;
use tauri::{AppHandle, Manager, State};
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_opener::OpenerExt;
use tokio::io::AsyncWriteExt;

#[tauri::command]
pub(crate) fn desktop_read_logs(state: State<'_, AppState>, max_lines: Option<usize>) -> Result<String, String> {
    let lines = max_lines.unwrap_or(500).clamp(1, 2000);
    Ok(state.logger.read_tail(lines, 1024 * 1024))
}

#[tauri::command]
pub(crate) async fn desktop_save_text_file(
    app: AppHandle,
    suggested_filename: String,
    content: String,
) -> Result<bool, String> {
    let safe_name = Path::new(&suggested_filename)
        .file_name()
        .and_then(|n| n.to_str())
        .filter(|n| !n.is_empty())
        .unwrap_or("feedweir-client.log")
        .to_string();

    let app_clone = app.clone();
    let picked = tauri::async_runtime::spawn_blocking(move || {
        app_clone
            .dialog()
            .file()
            .set_file_name(&safe_name)
            .blocking_save_file()
    })
    .await
    .map_err(|e| format!("文件对话框异常: {e}"))?;

    let Some(file_path) = picked else {
        return Ok(false);
    };
    let dest = file_path
        .into_path()
        .map_err(|e| format!("无法解析保存路径: {e}"))?;
    write_user_file_atomic(&dest, &content)?;
    Ok(true)
}

#[tauri::command]
pub(crate) async fn desktop_download_file(
    app: AppHandle,
    state: State<'_, AppState>,
    path: String,
    suggested_filename: String,
) -> Result<bool, String> {
    if !is_valid_api_relative_path(&path) {
        return Err("非法下载路径".to_string());
    }
    let (base_url, token) = read_connection_snapshot(&state)?;
    let safe_name = Path::new(&suggested_filename)
        .file_name()
        .and_then(|n| n.to_str())
        .filter(|n| !n.is_empty())
        .unwrap_or("feedweir-export.bin")
        .to_string();

    let app_clone = app.clone();
    let picked = tauri::async_runtime::spawn_blocking(move || {
        app_clone
            .dialog()
            .file()
            .set_file_name(&safe_name)
            .blocking_save_file()
    })
    .await
    .map_err(|e| format!("文件对话框异常: {e}"))?;

    let Some(file_path) = picked else {
        return Ok(false);
    };
    let dest = file_path
        .into_path()
        .map_err(|e| format!("无法解析保存路径: {e}"))?;

    let target = format!("{}{}", base_url, path);
    let mut req = state.client.get(&target).timeout(Duration::from_secs(300));
    if !token.is_empty() {
        req = req.header(AUTHORIZATION, format!("Bearer {}", token));
    }
    let mut resp = match req.send().await {
        Ok(r) => r,
        Err(e) => {
            state.logger.log("warn", "download", &format!("download failed: {e}"));
            return Err(format!("下载请求失败: {e}"));
        }
    };
    if !resp.status().is_success() {
        state.logger.log(
            "warn",
            "download",
            &format!("download failed status={}", resp.status().as_u16()),
        );
        return Err(format!("下载失败 (HTTP {})", resp.status().as_u16()));
    }

    let tmp_dest = PathBuf::from(format!(
        "{}.{}.{}.part",
        dest.display(),
        std::process::id(),
        CACHE_TMP_SEQ.fetch_add(1, Ordering::Relaxed)
    ));
    let mut file = tokio::fs::File::create(&tmp_dest)
        .await
        .map_err(|e| format!("创建目标文件失败: {e}"))?;
    let stream_res: Result<(), String> = async {
        while let Some(chunk) = resp
            .chunk()
            .await
            .map_err(|e| format!("读取下载流失败: {e}"))?
        {
            file.write_all(&chunk)
                .await
                .map_err(|e| format!("写入文件失败: {e}"))?;
        }
        file.flush().await.map_err(|e| format!("刷新文件失败: {e}"))?;
        Ok(())
    }
    .await;

    if let Err(err) = stream_res {
        drop(file);
        let _ = tokio::fs::remove_file(&tmp_dest).await;
        return Err(err);
    }
    drop(file);
    if let Err(err) = tokio::fs::rename(&tmp_dest, &dest).await {
        let _ = tokio::fs::remove_file(&tmp_dest).await;
        return Err(format!("保存文件失败: {err}"));
    }
    Ok(true)
}

#[tauri::command]
pub(crate) fn desktop_open_external(app: AppHandle, url: String) -> Result<(), String> {
    if !is_safe_external_url(&url) {
        return Err("仅允许打开 http:// 或 https:// 外部链接".to_string());
    }
    app.opener()
        .open_url(url, None::<&str>)
        .map_err(|e| format!("打开外部浏览器失败: {e}"))
}

#[tauri::command]
pub(crate) fn desktop_set_badge(app: AppHandle, count: u32) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        let title = if count > 0 {
            format!("({}) 讯堰 FeedWeir", count)
        } else {
            "讯堰 FeedWeir".to_string()
        };
        let _ = win.set_title(&title);
        let _ = win.set_badge_count(if count > 0 { Some(i64::from(count)) } else { None });
    }
    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        let tooltip = if count > 0 {
            format!("讯堰 FeedWeir - {} 篇未读", count)
        } else {
            "讯堰 FeedWeir".to_string()
        };
        let _ = tray.set_tooltip(Some(tooltip));
    }
    Ok(())
}

#[tauri::command]
pub(crate) fn desktop_is_fullscreen(app: AppHandle) -> bool {
    app.get_webview_window("main")
        .and_then(|win| win.is_fullscreen().ok())
        .unwrap_or(false)
}

#[tauri::command]
pub(crate) fn desktop_get_app_version(app: AppHandle) -> String {
    app.package_info().version.to_string()
}

#[tauri::command]
pub(crate) fn desktop_set_theme(app: AppHandle, theme: String) -> Result<(), String> {
    if let Some(win) = app.get_webview_window("main") {
        let next = match theme.trim().to_ascii_lowercase().as_str() {
            "dark" => Some(tauri::Theme::Dark),
            "light" | "sepia" => Some(tauri::Theme::Light),
            _ => None,
        };
        let _ = win.set_theme(next);
    }
    Ok(())
}

