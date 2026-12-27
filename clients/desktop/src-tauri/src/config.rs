use crate::media_cache::CACHE_TMP_SEQ;
use crate::AppState;
use serde::{Deserialize, Serialize};
use std::path::{Path, PathBuf};
use std::sync::atomic::Ordering;
use tauri::{AppHandle, Manager, State};
use url::Url;

#[derive(Debug, Clone, Serialize, Deserialize, Default)]
#[serde(rename_all = "camelCase")]
pub struct ServerProfile {
    pub id: String,
    pub name: String,
    pub local_url: String,
    pub remote_url: String,
    pub active_url: String,
    pub username: String,
    pub token: String,
}

fn default_close_to_tray() -> bool {
    true
}

#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopConfig {
    pub active_profile_id: String,
    pub profiles: Vec<ServerProfile>,
    #[serde(default = "default_close_to_tray")]
    pub close_to_tray: bool,
}

impl Default for DesktopConfig {
    fn default() -> Self {
        Self {
            active_profile_id: String::new(),
            profiles: Vec::new(),
            close_to_tray: true,
        }
    }
}

#[derive(Debug, Clone, Default)]
pub(crate) struct ActiveConnection {
    base_url: String,
    token: String,
}


pub fn normalize_server_url(raw: &str) -> Option<String> {
    let trimmed = raw.trim().trim_end_matches('/');
    if trimmed.is_empty() {
        return None;
    }
    let parsed = Url::parse(trimmed).ok()?;
    let scheme = parsed.scheme().to_ascii_lowercase();
    if scheme != "http" && scheme != "https" {
        return None;
    }
    if parsed.host_str()?.is_empty() {
        return None;
    }
    let mut out = format!("{}://{}", scheme, parsed.host_str()?);
    if let Some(port) = parsed.port() {
        out.push_str(&format!(":{}", port));
    }
    let path = parsed.path().trim_end_matches('/');
    if !path.is_empty() && path != "/" {
        out.push_str(path);
    }
    Some(out)
}


pub fn is_safe_external_url(raw: &str) -> bool {
    let Ok(u) = Url::parse(raw.trim()) else {
        return false;
    };
    let scheme = u.scheme().to_ascii_lowercase();
    (scheme == "http" || scheme == "https") && u.host_str().is_some()
}

pub(crate) fn config_file_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("无法获取配置目录: {e}"))?;
    std::fs::create_dir_all(&dir).map_err(|e| format!("创建配置目录失败: {e}"))?;
    Ok(dir.join("desktop_config.json"))
}

pub(crate) fn read_connection_snapshot(state: &AppState) -> Result<(String, String), String> {
    let guard = state
        .connection
        .read()
        .map_err(|_| "读取连接状态失败".to_string())?;
    if guard.base_url.is_empty() {
        return Err("尚未连接 FeedWeir 服务器".to_string());
    }
    Ok((guard.base_url.clone(), guard.token.clone()))
}

#[tauri::command]
pub(crate) fn load_desktop_config(app: AppHandle) -> Result<DesktopConfig, String> {
    let path = config_file_path(&app)?;
    if !path.exists() {
        return Ok(DesktopConfig::default());
    }
    let data = std::fs::read_to_string(&path).map_err(|e| format!("读取配置失败: {e}"))?;
    serde_json::from_str(&data).map_err(|e| format!("解析配置失败: {e}"))
}

fn write_file_atomic_with_mode(
    path: &Path,
    content: &str,
    mode: u32,
    create_dir_err: &str,
    write_err: &str,
    commit_err: &str,
) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("{create_dir_err}: {e}"))?;
    }
    let pid = std::process::id();
    let seq = CACHE_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
    let tmp_path = PathBuf::from(format!("{}.{}.{}.tmp", path.display(), pid, seq));
    let write_res: Result<(), std::io::Error> = (|| {
        use std::io::Write;
        let mut opts = std::fs::OpenOptions::new();
        opts.write(true).create(true).truncate(true);
        #[cfg(unix)]
        {
            use std::os::unix::fs::OpenOptionsExt;
            opts.mode(mode);
        }
        let mut file = opts.open(&tmp_path)?;
        file.write_all(content.as_bytes())?;
        file.sync_all()?;
        Ok(())
    })();
    if let Err(e) = write_res {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("{write_err}: {e}"));
    }
    #[cfg(unix)]
    if mode == 0o600 {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&tmp_path, std::fs::Permissions::from_mode(mode));
    }
    if let Err(e) = std::fs::rename(&tmp_path, path) {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("{commit_err}: {e}"));
    }
    Ok(())
}

pub(crate) fn write_user_file_atomic(path: &Path, content: &str) -> Result<(), String> {
    write_file_atomic_with_mode(
        path,
        content,
        0o644,
        "创建目标目录失败",
        "写入文件失败",
        "提交文件失败",
    )
}

fn write_config_atomic(path: &Path, json: &str) -> Result<(), String> {
    write_file_atomic_with_mode(
        path,
        json,
        0o600,
        "创建配置目录失败",
        "写入配置失败",
        "提交配置文件失败",
    )
}

#[tauri::command]
pub(crate) fn save_desktop_config(app: AppHandle, state: State<'_, AppState>, config: DesktopConfig) -> Result<(), String> {
    let path = config_file_path(&app)?;
    let json = serde_json::to_string_pretty(&config).map_err(|e| format!("序列化配置失败: {e}"))?;
    write_config_atomic(&path, &json)?;
    state.close_to_tray.store(config.close_to_tray, Ordering::Relaxed);
    Ok(())
}

#[tauri::command]
pub(crate) fn set_active_connection(state: State<'_, AppState>, base_url: String, token: String) -> Result<(), String> {
    let normalized = if base_url.trim().is_empty() {
        String::new()
    } else {
        normalize_server_url(&base_url).ok_or_else(|| "无效的服务器 URL".to_string())?
    };
    let mut guard = state
        .connection
        .write()
        .map_err(|_| "更新连接状态失败".to_string())?;
    guard.base_url = normalized;
    guard.token = token.trim().to_string();
    Ok(())
}


#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_normalize_server_url() {
        assert_eq!(
            normalize_server_url("http://192.168.1.10:8080/"),
            Some("http://192.168.1.10:8080".to_string())
        );
        assert_eq!(
            normalize_server_url("HTTPS://rss.example.com/sub/"),
            Some("https://rss.example.com/sub".to_string())
        );
        assert_eq!(normalize_server_url("ftp://example.com"), None);
        assert_eq!(normalize_server_url("javascript:alert(1)"), None);
        assert_eq!(normalize_server_url("   "), None);
    }


    #[test]
    fn test_is_safe_external_url() {
        assert!(is_safe_external_url("https://example.com/post"));
        assert!(is_safe_external_url("http://192.168.1.1:8080/"));
        assert!(!is_safe_external_url("file:///etc/passwd"));
        assert!(!is_safe_external_url("javascript:alert(1)"));
    }

    #[test]
    fn test_desktop_config_close_to_tray_default() {
        let legacy: DesktopConfig =
            serde_json::from_str(r#"{"activeProfileId":"p1","profiles":[]}"#).unwrap();
        assert!(legacy.close_to_tray);
        let explicit: DesktopConfig =
            serde_json::from_str(r#"{"activeProfileId":"p1","profiles":[],"closeToTray":false}"#)
                .unwrap();
        assert!(!explicit.close_to_tray);
    }

    #[test]
    fn test_write_config_atomic_mode() {
        let dir = std::env::temp_dir().join(format!("feedweir-cfg-test-{}", std::process::id()));
        let cfg_path = dir.join("desktop_config.json");
        write_config_atomic(&cfg_path, r#"{"activeProfileId":"p1","profiles":[]}"#).unwrap();
        let read_back = std::fs::read_to_string(&cfg_path).unwrap();
        assert!(read_back.contains("\"p1\""));
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = std::fs::metadata(&cfg_path).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o600);
        }
        let _ = std::fs::remove_dir_all(&dir);
    }
}
