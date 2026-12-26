use base64::Engine;
use reqwest::header::{ACCEPT_RANGES, AUTHORIZATION, CONTENT_RANGE, CONTENT_TYPE, RANGE};
use reqwest::multipart::{Form, Part};
use reqwest::Method;
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, RwLock};
use std::time::{Duration, Instant, SystemTime};
use tauri::http::{header, Request as HttpRequest, Response as HttpResponse, StatusCode};
use tauri::menu::{MenuBuilder, MenuItemBuilder, PredefinedMenuItem, SubmenuBuilder};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, State};
use tokio::io::AsyncWriteExt;
use tokio::sync::{broadcast, Semaphore};
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_opener::OpenerExt;
use url::Url;

const TRAY_ID: &str = "feedweir-tray";
const MEDIA_CONCURRENCY_LIMIT: usize = 8;
const MEDIA_CACHE_MAX_BYTES: u64 = 256 * 1024 * 1024;
const MEDIA_CACHE_LOW_WATER_BYTES: u64 = 200 * 1024 * 1024;
const MEDIA_CACHE_MAX_ENTRY_BYTES: usize = 15 * 1024 * 1024;
const MEDIA_CACHE_PRUNE_INTERVAL: u64 = 32;
const LOG_FILE_NAME: &str = "feedweir-desktop.log";
const LOG_MAX_BYTES: u64 = 5 * 1024 * 1024;
const LOG_MAX_BACKUPS: usize = 3;
static CACHE_TMP_SEQ: AtomicU64 = AtomicU64::new(0);
static CACHE_WRITE_COUNT: AtomicU64 = AtomicU64::new(0);
static CACHE_PRUNE_RUNNING: AtomicBool = AtomicBool::new(false);

fn redact_embedded_urls(input: &str) -> String {
    let schemes = [
        "https://", "http://", "socks5h://", "socks5://", "socks4a://", "socks4://",
    ];
    let lower = input.to_ascii_lowercase();
    let bytes = input.as_bytes();
    let lower_bytes = lower.as_bytes();
    let mut out = String::with_capacity(input.len());
    let mut i = 0usize;
    while i < bytes.len() {
        let mut matched_scheme: Option<&str> = None;
        for &sch in &schemes {
            if lower_bytes[i..].starts_with(sch.as_bytes()) {
                let prev_is_alnum = i > 0
                    && (bytes[i - 1].is_ascii_alphanumeric() || bytes[i - 1] == b'_');
                if !prev_is_alnum {
                    matched_scheme = Some(sch);
                    break;
                }
            }
        }
        if let Some(sch) = matched_scheme {
            let start = i;
            let rest_start = start + sch.len();
            let mut end = rest_start;
            while end < bytes.len() {
                let b = bytes[end];
                if b.is_ascii_whitespace()
                    || matches!(b, b'"' | b'\'' | b'<' | b'>' | b')' | b']' | b'}' | b',' | b';')
                {
                    break;
                }
                end += 1;
            }
            // Trim trailing sentence punctuation.
            let mut clean_end = end;
            while clean_end > rest_start && matches!(bytes[clean_end - 1], b'.' | b':') {
                clean_end -= 1;
            }
            let after_scheme = &input[rest_start..clean_end];
            let auth_end = after_scheme
                .find(|c| matches!(c, '/' | '?' | '#'))
                .unwrap_or(after_scheme.len());
            let raw_auth = &after_scheme[..auth_end];
            let host = raw_auth.rsplit('@').next().unwrap_or(raw_auth);
            if host.is_empty() {
                out.push_str("[redacted-url]");
            } else {
                out.push_str(sch);
                out.push_str(host);
            }
            out.push_str(&input[clean_end..end]);
            i = end;
            continue;
        }
        let ch = input[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

fn redact_auth_schemes(input: &str) -> String {
    let lower = input.to_ascii_lowercase();
    let bytes = input.as_bytes();
    let lower_bytes = lower.as_bytes();
    let mut out = String::with_capacity(input.len());
    let mut i = 0usize;
    while i < bytes.len() {
        let mut matched: Option<&str> = None;
        for &sch in &["bearer", "basic"] {
            if lower_bytes[i..].starts_with(sch.as_bytes()) {
                let prev_ok = i == 0 || !bytes[i - 1].is_ascii_alphanumeric();
                let next_i = i + sch.len();
                let next_ok = next_i < bytes.len() && bytes[next_i].is_ascii_whitespace();
                if prev_ok && next_ok {
                    matched = Some(&input[i..next_i]);
                    break;
                }
            }
        }
        if let Some(orig_sch) = matched {
            out.push_str(orig_sch);
            out.push(' ');
            let mut j = i + orig_sch.len();
            while j < bytes.len() && bytes[j].is_ascii_whitespace() {
                j += 1;
            }
            while j < bytes.len() {
                let b = bytes[j];
                if b.is_ascii_alphanumeric()
                    || matches!(b, b'.' | b'_' | b'~' | b'+' | b'/' | b'=' | b'-')
                {
                    j += 1;
                } else {
                    break;
                }
            }
            out.push_str("[REDACTED]");
            i = j;
            continue;
        }
        let ch = input[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

fn is_sensitive_key_name(key: &str) -> bool {
    let k = key.to_ascii_lowercase();
    const SUFFIXES: &[&str] = &[
        "password",
        "passwd",
        "pwd",
        "secret",
        "token",
        "api_key",
        "api-key",
        "apikey",
        "cookie",
        "set-cookie",
        "authorization",
        "sig",
        "signature",
        "session",
        "username",
        "raw_query",
        "rawquery",
        "feedweir_session",
    ];
    SUFFIXES.iter().any(|s| k == *s || k.ends_with(&format!("_{s}")) || k.ends_with(&format!("-{s}")) || k.ends_with(&format!(".{s}")))
}

fn redact_sensitive_kv(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut out = String::with_capacity(input.len());
    let mut i = 0usize;
    while i < bytes.len() {
        let b = bytes[i];
        let is_key_char = |c: u8| c.is_ascii_alphanumeric() || matches!(c, b'_' | b'-' | b'.');
        if b == b'"' || is_key_char(b) {
            let quoted_key = b == b'"';
            let key_start = if quoted_key { i + 1 } else { i };
            let mut key_end = key_start;
            while key_end < bytes.len() && is_key_char(bytes[key_end]) {
                key_end += 1;
            }
            let prev_ok = i == 0 || !is_key_char(bytes[i - 1]);
            let after_key = if quoted_key {
                if key_end < bytes.len() && bytes[key_end] == b'"' {
                    Some(key_end + 1)
                } else {
                    None
                }
            } else if prev_ok && key_end > key_start {
                Some(key_end)
            } else {
                None
            };
            if let Some(mut sep_pos) = after_key {
                let key_slice = &input[key_start..key_end];
                if key_slice.len() >= 3 && is_sensitive_key_name(key_slice) {
                    while sep_pos < bytes.len() && matches!(bytes[sep_pos], b' ' | b'\t') {
                        sep_pos += 1;
                    }
                    if sep_pos < bytes.len() && matches!(bytes[sep_pos], b'=' | b':') {
                        let sep_ch = bytes[sep_pos] as char;
                        let mut val_start = sep_pos + 1;
                        while val_start < bytes.len() && matches!(bytes[val_start], b' ' | b'\t') {
                            val_start += 1;
                        }
                        if val_start < bytes.len() {
                            if quoted_key {
                                out.push('"');
                                out.push_str(key_slice);
                                out.push('"');
                            } else {
                                out.push_str(key_slice);
                            }
                            out.push(sep_ch);
                            let mut val_end = val_start;
                            if bytes[val_start] == b'"' || bytes[val_start] == b'\'' {
                                let q = bytes[val_start];
                                val_end += 1;
                                while val_end < bytes.len() && bytes[val_end] != q {
                                    val_end += 1;
                                }
                                if val_end < bytes.len() {
                                    val_end += 1;
                                }
                                out.push(q as char);
                                out.push_str("[REDACTED]");
                                out.push(q as char);
                            } else {
                                while val_end < bytes.len()
                                    && !bytes[val_end].is_ascii_whitespace()
                                    && !matches!(bytes[val_end], b',' | b';' | b'"' | b'\'' | b'&' | b'}' | b')')
                                {
                                    val_end += 1;
                                }
                                out.push_str("[REDACTED]");
                            }
                            i = val_end;
                            continue;
                        }
                    }
                }
            }
        }
        let ch = input[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }
    out
}

fn redact_log_text(raw: &str) -> String {
    if raw.is_empty() {
        return String::new();
    }
    let step1 = redact_embedded_urls(raw);
    let step2 = redact_auth_schemes(&step1);
    let mut out = redact_sensitive_kv(&step2);
    if out.len() > 1024 {
        let mut cut = 1024;
        while cut > 0 && !out.is_char_boundary(cut) {
            cut -= 1;
        }
        out.truncate(cut);
        out.push_str("...(truncated)");
    }
    out
}

fn unix_timestamp_iso_approx() -> String {
    let secs = SystemTime::now()
        .duration_since(SystemTime::UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    // Civil date conversion from Unix epoch seconds (Howard Hinnant algorithm).
    let days = (secs / 86400) as i64;
    let rem = secs % 86400;
    let hh = rem / 3600;
    let mm = (rem % 3600) / 60;
    let ss = rem % 60;
    let z = days + 719468;
    let era = if z >= 0 { z } else { z - 146096 } / 146097;
    let doe = (z - era * 146097) as u64;
    let yoe = (doe - doe / 1460 + doe / 36524 - doe / 146096) / 365;
    let y = (yoe as i64) + era * 400;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = if m <= 2 { y + 1 } else { y };
    format!("{y:04}-{m:02}-{d:02}T{hh:02}:{mm:02}:{ss:02}Z")
}

#[derive(Clone)]
struct DesktopLogger {
    inner: Arc<Mutex<DesktopLoggerInner>>,
}

struct DesktopLoggerInner {
    path: PathBuf,
    max_bytes: u64,
    max_backups: usize,
}

impl DesktopLogger {
    fn new(log_dir: PathBuf, max_bytes: u64, max_backups: usize) -> Self {
        let _ = std::fs::create_dir_all(&log_dir);
        Self {
            inner: Arc::new(Mutex::new(DesktopLoggerInner {
                path: log_dir.join(LOG_FILE_NAME),
                max_bytes,
                max_backups: max_backups.max(1),
            })),
        }
    }

    fn log(&self, level: &str, scope: &str, msg: &str) {
        let clean = redact_log_text(msg);
        let line = format!(
            "{} [{}] [{}] {}\n",
            unix_timestamp_iso_approx(),
            level.to_ascii_uppercase(),
            scope,
            clean.trim_end()
        );
        let Ok(guard) = self.inner.lock() else {
            return;
        };
        if let Some(parent) = guard.path.parent() {
            let _ = std::fs::create_dir_all(parent);
        }
        let cur_len = std::fs::metadata(&guard.path).map(|m| m.len()).unwrap_or(0);
        if guard.max_bytes > 0 && cur_len > 0 && cur_len.saturating_add(line.len() as u64) > guard.max_bytes {
            for i in (1..guard.max_backups).rev() {
                let src = PathBuf::from(format!("{}.{}", guard.path.display(), i));
                let dst = PathBuf::from(format!("{}.{}", guard.path.display(), i + 1));
                if src.exists() {
                    let _ = std::fs::remove_file(&dst);
                    let _ = std::fs::rename(&src, &dst);
                }
            }
            let first = PathBuf::from(format!("{}.1", guard.path.display()));
            if guard.path.exists() {
                let _ = std::fs::remove_file(&first);
                let _ = std::fs::rename(&guard.path, &first);
            }
        }
        use std::io::Write;
        if let Ok(mut f) = std::fs::OpenOptions::new()
            .create(true)
            .append(true)
            .open(&guard.path)
        {
            let _ = f.write_all(line.as_bytes());
        }
    }

    fn read_tail(&self, max_lines: usize, max_bytes: usize) -> String {
        let Ok(guard) = self.inner.lock() else {
            return String::new();
        };
        let mut files = vec![guard.path.clone()];
        for i in 1..=guard.max_backups {
            files.push(PathBuf::from(format!("{}.{}", guard.path.display(), i)));
        }
        let mut rem = max_bytes;
        let mut chunks: Vec<Vec<u8>> = Vec::new();
        let mut line_est = 0usize;
        for fpath in files {
            if rem == 0 || line_est >= max_lines {
                break;
            }
            let Ok(bytes) = std::fs::read(&fpath) else {
                continue;
            };
            if bytes.is_empty() {
                continue;
            }
            let slice = if bytes.len() > rem {
                let start = bytes.len() - rem;
                let mut adj = start;
                if let Some(nl) = bytes[start..].iter().position(|&b| b == b'\n') {
                    adj = start + nl + 1;
                }
                bytes[adj..].to_vec()
            } else {
                bytes
            };
            rem = rem.saturating_sub(slice.len());
            line_est += slice.iter().filter(|&&b| b == b'\n').count() + 1;
            chunks.push(slice);
        }
        chunks.reverse();
        let mut lines: Vec<String> = Vec::new();
        for ch in chunks {
            let txt = String::from_utf8_lossy(&ch);
            for l in txt.lines() {
                if !l.trim().is_empty() {
                    lines.push(l.to_string());
                }
            }
        }
        if lines.len() > max_lines {
            lines = lines.split_off(lines.len() - max_lines);
        }
        lines.join("\n")
    }
}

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

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct ProbeResult {
    pub url: String,
    pub latency_ms: u64,
    pub source: String,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct UploadFilePayload {
    pub field_name: String,
    pub file_name: String,
    pub content_type: String,
    pub base64: String,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopHttpRequest {
    pub path: String,
    pub method: String,
    pub headers: Option<HashMap<String, String>>,
    pub body: Option<String>,
    pub upload_file: Option<UploadFilePayload>,
}

#[derive(Debug, Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct DesktopHttpResponse {
    pub status: u16,
    pub body: String,
    pub content_type: String,
}

#[derive(Debug, Clone, Default)]
struct ActiveConnection {
    base_url: String,
    token: String,
}

#[derive(Debug, Clone)]
struct CachedMediaPayload {
    status: StatusCode,
    content_type: String,
    content_range: Option<String>,
    accept_ranges: Option<String>,
    bytes: Arc<Vec<u8>>,
}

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

fn is_valid_share_code(code: &str) -> bool {
    (6..=16).contains(&code.len()) && code.bytes().all(|b| b.is_ascii_alphanumeric())
}

fn is_valid_public_id(kind: u8, s: &str) -> bool {
    let bytes = s.as_bytes();
    bytes.len() == 11 && bytes[0] == kind && bytes[1..].iter().all(|b| b.is_ascii_alphanumeric())
}

fn is_valid_post_ref(s: &str) -> bool {
    (!s.is_empty() && s.bytes().all(|b| b.is_ascii_digit())) || is_valid_public_id(b'p', s)
}

fn is_valid_feed_ref(s: &str) -> bool {
    (!s.is_empty() && s.bytes().all(|b| b.is_ascii_digit())) || is_valid_public_id(b'f', s)
}

fn sanitize_deep_link_url(raw: &str) -> Option<String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.len() > 4096 {
        return None;
    }
    if trimmed.bytes().any(|b| b < 0x20 || b == 0x7f) {
        return None;
    }
    let lower = trimmed.to_ascii_lowercase();
    if lower.starts_with("feedweir://open?") || lower == "feedweir://open" {
        return Some(trimmed.to_string());
    }
    if lower.starts_with("feedweir://s/") {
        let rest = &trimmed["feedweir://s/".len()..];
        let code = rest.split(['?', '#']).next().unwrap_or("");
        if is_valid_share_code(code) {
            return Some(trimmed.to_string());
        }
    }
    if lower.starts_with("feedweir://post/") {
        let rest = &trimmed["feedweir://post/".len()..];
        let id_part = rest.split(['?', '#']).next().unwrap_or("");
        if is_valid_post_ref(id_part) {
            return Some(trimmed.to_string());
        }
    }
    if lower.starts_with("feedweir://feed/") {
        let rest = &trimmed["feedweir://feed/".len()..];
        let id_part = rest.split(['?', '#']).next().unwrap_or("");
        if is_valid_feed_ref(id_part) {
            return Some(trimmed.to_string());
        }
    }
    if let Ok(parsed) = url::Url::parse(trimmed) {
        let scheme = parsed.scheme().to_ascii_lowercase();
        let path = parsed.path().trim_end_matches('/');
        if scheme == "http" || scheme == "https" {
            if path == "/open" && parsed.query().is_some() {
                return Some(trimmed.to_string());
            }
            if let Some(code) = path.strip_prefix("/s/") {
                if is_valid_share_code(code) {
                    return Some(trimmed.to_string());
                }
            }
            if let Some(id_part) = path.strip_prefix("/post/") {
                if is_valid_post_ref(id_part) {
                    return Some(trimmed.to_string());
                }
            }
            if let Some(id_part) = path.strip_prefix("/feeds/") {
                if is_valid_feed_ref(id_part) {
                    return Some(trimmed.to_string());
                }
            }
        }
    }
    None
}

fn dispatch_or_queue_deep_link(app: &AppHandle, raw: &str) {
    let Some(clean) = sanitize_deep_link_url(raw) else {
        return;
    };
    let state = app.state::<AppState>();
    state.logger.log("info", "deeplink", "received deep link");
    if let Ok(mut slot) = state.pending_deep_link.lock() {
        *slot = Some(clean.clone());
    }
    show_main_window(app);
    if let (Some(win), Ok(json_str)) = (
        app.get_webview_window("main"),
        serde_json::to_string(&clean),
    ) {
        let script = format!(
            "window.dispatchEvent(new CustomEvent('feedweir-deep-link',{{detail:{json_str}}}))"
        );
        let _ = win.eval(&script);
    }
}

#[tauri::command]
fn desktop_take_pending_deep_link(state: State<'_, AppState>) -> Option<String> {
    state.pending_deep_link.lock().ok()?.take()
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

pub fn is_valid_api_relative_path(raw: &str) -> bool {
    let trimmed = raw.trim();
    if trimmed.contains('\r') || trimmed.contains('\n') {
        return false;
    }
    let path_only = trimmed.split('?').next().unwrap_or("");
    if !path_only.starts_with("/api/") {
        return false;
    }
    if path_only.starts_with("//")
        || path_only.contains("://")
        || path_only.contains("..")
        || path_only.contains('\\')
        || path_only.contains('#')
        || path_only.contains('@')
    {
        return false;
    }
    true
}

fn percent_decode_segment(raw: &str) -> Option<String> {
    let bytes = raw.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            if i + 2 >= bytes.len() {
                return None;
            }
            let hi = (bytes[i + 1] as char).to_digit(16)? as u8;
            let lo = (bytes[i + 2] as char).to_digit(16)? as u8;
            out.push((hi << 4) | lo);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8(out).ok()
}

fn is_valid_feed_dir_segment(raw_prefix: &str) -> bool {
    let Some(decoded) = percent_decode_segment(raw_prefix) else {
        return false;
    };
    if decoded.is_empty() {
        return false;
    }
    if decoded.contains('/') || decoded.contains('\\') || decoded.contains("..") || decoded.contains('\0') {
        return false;
    }
    // Legacy 2-hex bucket
    if decoded.len() == 2 && decoded.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f')) {
        return true;
    }
    // v1.0.1 per-feed bucket: feed-<digits> or feed-<digits>_<slug>
    let Some(rest) = decoded.strip_prefix("feed-") else {
        return false;
    };
    let (id_part, slug_opt) = match rest.split_once('_') {
        Some((id, slug)) => (id, Some(slug)),
        None => (rest, None),
    };
    if id_part.is_empty() || !id_part.bytes().all(|b| b.is_ascii_digit()) {
        return false;
    }
    if let Some(slug) = slug_opt {
        let mut count = 0usize;
        for ch in slug.chars() {
            count += 1;
            if count > 80 {
                return false;
            }
            if !(ch.is_alphanumeric() || ch == '_' || ch == '-') {
                return false;
            }
        }
        if count == 0 {
            return false;
        }
    }
    true
}

pub fn is_valid_media_request_path(path: &str, query: Option<&str>) -> bool {
    if path == "/api/media/proxy" {
        return query
            .map(|q| {
                url::form_urlencoded::parse(q.as_bytes())
                    .any(|(k, v)| k == "url" && !v.trim().is_empty())
            })
            .unwrap_or(false);
    }
    if let Some(rel) = path.strip_prefix("/api/media/asset/") {
        let mut parts = rel.split('/');
        let Some(prefix) = parts.next() else {
            return false;
        };
        let Some(filename) = parts.next() else {
            return false;
        };
        if parts.next().is_some() {
            return false;
        }
        if !is_valid_feed_dir_segment(prefix) {
            return false;
        }
        let Some((hash, ext)) = filename.split_once('.') else {
            return false;
        };
        if hash.len() != 64 || !hash.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f')) {
            return false;
        }
        if ext.is_empty() || ext.len() > 8 || !ext.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'z')) {
            return false;
        }
        return true;
    }
    false
}

pub fn is_safe_external_url(raw: &str) -> bool {
    let Ok(u) = Url::parse(raw.trim()) else {
        return false;
    };
    let scheme = u.scheme().to_ascii_lowercase();
    (scheme == "http" || scheme == "https") && u.host_str().is_some()
}

fn config_file_path(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("无法获取配置目录: {e}"))?;
    std::fs::create_dir_all(&dir).map_err(|e| format!("创建配置目录失败: {e}"))?;
    Ok(dir.join("desktop_config.json"))
}

fn read_connection_snapshot(state: &AppState) -> Result<(String, String), String> {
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
fn load_desktop_config(app: AppHandle) -> Result<DesktopConfig, String> {
    let path = config_file_path(&app)?;
    if !path.exists() {
        return Ok(DesktopConfig::default());
    }
    let data = std::fs::read_to_string(&path).map_err(|e| format!("读取配置失败: {e}"))?;
    serde_json::from_str(&data).map_err(|e| format!("解析配置失败: {e}"))
}

fn write_user_file_atomic(path: &Path, content: &str) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("创建目标目录失败: {e}"))?;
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
            opts.mode(0o644);
        }
        let mut file = opts.open(&tmp_path)?;
        file.write_all(content.as_bytes())?;
        file.sync_all()?;
        Ok(())
    })();
    if let Err(e) = write_res {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("写入文件失败: {e}"));
    }
    if let Err(e) = std::fs::rename(&tmp_path, path) {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("提交文件失败: {e}"));
    }
    Ok(())
}

fn write_config_atomic(path: &Path, json: &str) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent).map_err(|e| format!("创建配置目录失败: {e}"))?;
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
            opts.mode(0o600);
        }
        let mut file = opts.open(&tmp_path)?;
        file.write_all(json.as_bytes())?;
        file.sync_all()?;
        Ok(())
    })();
    if let Err(e) = write_res {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("写入配置失败: {e}"));
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = std::fs::set_permissions(&tmp_path, std::fs::Permissions::from_mode(0o600));
    }
    if let Err(e) = std::fs::rename(&tmp_path, path) {
        let _ = std::fs::remove_file(&tmp_path);
        return Err(format!("提交配置文件失败: {e}"));
    }
    Ok(())
}

#[tauri::command]
fn save_desktop_config(app: AppHandle, state: State<'_, AppState>, config: DesktopConfig) -> Result<(), String> {
    let path = config_file_path(&app)?;
    let json = serde_json::to_string_pretty(&config).map_err(|e| format!("序列化配置失败: {e}"))?;
    write_config_atomic(&path, &json)?;
    state.close_to_tray.store(config.close_to_tray, Ordering::Relaxed);
    Ok(())
}

#[tauri::command]
fn set_active_connection(state: State<'_, AppState>, base_url: String, token: String) -> Result<(), String> {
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

fn format_probe_error(base_url: &str, err: &reqwest::Error) -> String {
    let raw = err.to_string().to_ascii_lowercase();
    if err.is_timeout() || raw.contains("timed out") {
        format!("连接超时 ({base_url})：请检查地址可达性、防火墙或代理设置")
    } else if raw.contains("certificate") || raw.contains("tls") || raw.contains("ssl") || raw.contains("x509") {
        format!("TLS 证书校验失败 ({base_url})：请检查 HTTPS 证书是否受信任或改用内网 HTTP 地址")
    } else if raw.contains("connection refused") {
        format!("连接被拒绝 ({base_url})：请确认 FeedWeir 服务端已启动且端口正确")
    } else if raw.contains("dns") || raw.contains("failed to lookup") || raw.contains("no such host") {
        format!("域名解析失败 ({base_url})：请检查域名拼写或 DNS 设置")
    } else {
        format!("无法连接 ({base_url})：请检查网络或服务端状态")
    }
}

async fn check_health(client: &reqwest::Client, base_url: &str, timeout: Duration) -> Result<u64, String> {
    let start = Instant::now();
    let target = format!("{}/api/health", base_url);
    let resp = client
        .get(&target)
        .timeout(timeout)
        .send()
        .await
        .map_err(|e| format_probe_error(base_url, &e))?;
    if !resp.status().is_success() {
        return Err(format!("健康检查返回 HTTP {}", resp.status().as_u16()));
    }
    let text = resp
        .text()
        .await
        .map_err(|e| format!("读取健康检查响应失败: {}", e))?;
    let parsed: serde_json::Value =
        serde_json::from_str(&text).map_err(|_| "目标服务不是有效的 FeedWeir 实例".to_string())?;
    if parsed.get("app").and_then(|v| v.as_str()) != Some("feedweir") {
        return Err("目标服务不是 FeedWeir 实例".to_string());
    }
    Ok(start.elapsed().as_millis() as u64)
}

async fn probe_server_endpoints(
    client: &reqwest::Client,
    local_url: &str,
    remote_url: &str,
) -> Result<ProbeResult, String> {
    let local = normalize_server_url(local_url);
    let remote = normalize_server_url(remote_url);
    match (local, remote) {
        (None, None) => Err("请至少填写一个合法的 http:// 或 https:// 服务器地址".to_string()),
        (Some(l_url), None) => {
            let ms = check_health(client, &l_url, Duration::from_millis(1800)).await?;
            Ok(ProbeResult {
                url: l_url,
                latency_ms: ms,
                source: "local".to_string(),
            })
        }
        (None, Some(r_url)) => {
            let ms = check_health(client, &r_url, Duration::from_secs(5)).await?;
            Ok(ProbeResult {
                url: r_url,
                latency_ms: ms,
                source: "remote".to_string(),
            })
        }
        (Some(l_url), Some(r_url)) => {
            let local_fut = check_health(client, &l_url, Duration::from_millis(1800));
            let remote_fut = check_health(client, &r_url, Duration::from_secs(5));
            tokio::pin!(local_fut);
            tokio::pin!(remote_fut);

            tokio::select! {
                l_res = &mut local_fut => {
                    if let Ok(ms) = l_res {
                        return Ok(ProbeResult {
                            url: l_url.clone(),
                            latency_ms: ms,
                            source: "local".to_string(),
                        });
                    }
                    match remote_fut.await {
                        Ok(ms) => Ok(ProbeResult {
                            url: r_url.clone(),
                            latency_ms: ms,
                            source: "remote".to_string(),
                        }),
                        Err(r_err) => {
                            let l_msg = l_res.err().unwrap_or_default();
                            Err(format!("内网与外网地址均无法连接。\n• 内网：{l_msg}\n• 外网：{r_err}"))
                        }
                    }
                }
                r_res = &mut remote_fut => {
                    let l_res = (&mut local_fut).await;
                    if let Ok(ms) = l_res {
                        return Ok(ProbeResult {
                            url: l_url.clone(),
                            latency_ms: ms,
                            source: "local".to_string(),
                        });
                    }
                    match r_res {
                        Ok(ms) => Ok(ProbeResult {
                            url: r_url.clone(),
                            latency_ms: ms,
                            source: "remote".to_string(),
                        }),
                        Err(r_err) => {
                            let l_msg = l_res.err().unwrap_or_default();
                            Err(format!("内网与外网地址均无法连接。\n• 内网：{l_msg}\n• 外网：{r_err}"))
                        }
                    }
                }
            }
        }
    }
}

#[tauri::command]
async fn desktop_probe_server(
    state: State<'_, AppState>,
    local_url: String,
    remote_url: String,
) -> Result<ProbeResult, String> {
    match probe_server_endpoints(&state.client, &local_url, &remote_url).await {
        Ok(res) => {
            state.logger.log(
                "info",
                "probe",
                &format!("server probe succeeded source={} latency_ms={}", res.source, res.latency_ms),
            );
            Ok(res)
        }
        Err(err) => {
            state.logger.log("warn", "probe", &format!("server probe failed: {err}"));
            Err(err)
        }
    }
}

struct RawApiResponse {
    status: u16,
    content_type: String,
    request_id: String,
    export_truncated: String,
    content_disposition: String,
    body: Vec<u8>,
}

fn encode_desktop_http_frame(
    status: u16,
    content_type: &str,
    request_id: &str,
    export_truncated: &str,
    content_disposition: &str,
    body: &[u8],
) -> Result<Vec<u8>, String> {
    let mut header_obj = serde_json::json!({
        "status": status,
        "contentType": content_type,
        "requestId": request_id,
    });
    if !export_truncated.is_empty() {
        header_obj["exportTruncated"] = serde_json::Value::String(export_truncated.to_string());
    }
    if !content_disposition.is_empty() {
        header_obj["contentDisposition"] = serde_json::Value::String(content_disposition.to_string());
    }
    let header_json = serde_json::to_vec(&header_obj)
        .map_err(|e| format!("序列化响应头失败: {e}"))?;
    let header_len: u32 = header_json
        .len()
        .try_into()
        .map_err(|_| "响应头长度溢出".to_string())?;
    let mut out = Vec::with_capacity(4 + header_json.len() + body.len());
    out.extend_from_slice(&header_len.to_be_bytes());
    out.extend_from_slice(&header_json);
    out.extend_from_slice(body);
    Ok(out)
}

async fn forward_api_request_bytes(
    client: &reqwest::Client,
    base_url: &str,
    token: &str,
    request: DesktopHttpRequest,
) -> Result<RawApiResponse, String> {
    if !is_valid_api_relative_path(&request.path) {
        return Err("非法 API 路径".to_string());
    }
    let target = format!("{}{}", base_url, request.path);
    let method = Method::from_bytes(request.method.trim().to_ascii_uppercase().as_bytes())
        .map_err(|_| "不支持的 HTTP 方法".to_string())?;

    let mut req = client.request(method, &target).timeout(Duration::from_secs(60));
    if !token.is_empty() {
        req = req.header(AUTHORIZATION, format!("Bearer {}", token));
    }
    if let Some(headers) = request.headers {
        for (k, v) in headers {
            if !k.eq_ignore_ascii_case("authorization") && !k.eq_ignore_ascii_case("cookie") {
                req = req.header(&k, v);
            }
        }
    }

    if let Some(upload) = request.upload_file {
        let bytes = base64::engine::general_purpose::STANDARD
            .decode(upload.base64.as_bytes())
            .map_err(|e| format!("解码上传文件失败: {e}"))?;
        let part = Part::bytes(bytes)
            .file_name(upload.file_name)
            .mime_str(&upload.content_type)
            .map_err(|e| format!("构造上传载荷失败: {e}"))?;
        let form = Form::new().part(upload.field_name, part);
        req = req.multipart(form);
    } else if let Some(body) = request.body {
        req = req.body(body);
    }

    let resp = req.send().await.map_err(|e| {
        if e.is_connect() {
            format!("连接服务端失败: {e}")
        } else {
            format!("请求服务端失败: {e}")
        }
    })?;
    let status = resp.status().as_u16();
    let content_type = resp
        .headers()
        .get(CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let request_id = resp
        .headers()
        .get("x-request-id")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let export_truncated = resp
        .headers()
        .get("x-export-truncated")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let content_disposition = resp
        .headers()
        .get("content-disposition")
        .and_then(|v| v.to_str().ok())
        .unwrap_or("")
        .to_string();
    let body = resp.bytes().await.map_err(|e| format!("读取响应失败: {e}"))?.to_vec();

    Ok(RawApiResponse {
        status,
        content_type,
        request_id,
        export_truncated,
        content_disposition,
        body,
    })
}

#[cfg(test)]
async fn forward_api_request(
    client: &reqwest::Client,
    base_url: &str,
    token: &str,
    request: DesktopHttpRequest,
) -> Result<DesktopHttpResponse, String> {
    let raw = forward_api_request_bytes(client, base_url, token, request).await?;
    Ok(DesktopHttpResponse {
        status: raw.status,
        body: String::from_utf8_lossy(&raw.body).into_owned(),
        content_type: raw.content_type,
    })
}

#[tauri::command]
async fn desktop_http_request(
    state: State<'_, AppState>,
    request: DesktopHttpRequest,
) -> Result<tauri::ipc::Response, String> {
    let method_for_log = request.method.clone();
    let path_only = request.path.split('?').next().unwrap_or(&request.path).to_string();
    let (base_url, token) = read_connection_snapshot(&state)?;
    let raw = match forward_api_request_bytes(&state.client, &base_url, &token, request).await {
        Ok(r) => r,
        Err(err) => {
            state.logger.log(
                "warn",
                "http",
                &format!("{method_for_log} {path_only} failed: {err}"),
            );
            return Err(err);
        }
    };
    if raw.status >= 400 {
        state.logger.log(
            if raw.status >= 500 { "error" } else { "warn" },
            "http",
            &format!("{method_for_log} {path_only} status={} req_id={}", raw.status, raw.request_id),
        );
    }
    let frame = encode_desktop_http_frame(
        raw.status,
        &raw.content_type,
        &raw.request_id,
        &raw.export_truncated,
        &raw.content_disposition,
        &raw.body,
    )?;
    Ok(tauri::ipc::Response::new(frame))
}

#[tauri::command]
fn desktop_read_logs(state: State<'_, AppState>, max_lines: Option<usize>) -> Result<String, String> {
    let lines = max_lines.unwrap_or(500).clamp(1, 2000);
    Ok(state.logger.read_tail(lines, 1024 * 1024))
}

#[tauri::command]
async fn desktop_save_text_file(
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
async fn desktop_download_file(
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
fn desktop_open_external(app: AppHandle, url: String) -> Result<(), String> {
    if !is_safe_external_url(&url) {
        return Err("仅允许打开 http:// 或 https:// 外部链接".to_string());
    }
    app.opener()
        .open_url(url, None::<&str>)
        .map_err(|e| format!("打开外部浏览器失败: {e}"))
}

#[tauri::command]
fn desktop_set_badge(app: AppHandle, count: u32) -> Result<(), String> {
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
fn desktop_is_fullscreen(app: AppHandle) -> bool {
    app.get_webview_window("main")
        .and_then(|win| win.is_fullscreen().ok())
        .unwrap_or(false)
}

#[tauri::command]
fn desktop_get_app_version(app: AppHandle) -> String {
    app.package_info().version.to_string()
}

#[tauri::command]
fn desktop_set_theme(app: AppHandle, theme: String) -> Result<(), String> {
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

fn cache_paths(cache_dir: &Path, key: &str) -> (PathBuf, PathBuf) {
    let mut hasher = Sha256::new();
    hasher.update(key.as_bytes());
    let hex = format!("{:x}", hasher.finalize());
    (
        cache_dir.join(format!("{}.bin", hex)),
        cache_dir.join(format!("{}.ct", hex)),
    )
}

fn build_error_response(status: StatusCode, msg: &str) -> HttpResponse<Vec<u8>> {
    HttpResponse::builder()
        .status(status)
        .header(header::CONTENT_TYPE, "text/plain; charset=utf-8")
        .body(msg.as_bytes().to_vec())
        .unwrap_or_else(|_| HttpResponse::new(Vec::new()))
}

fn prune_media_cache_dir(cache_dir: &Path, max_bytes: u64, low_water_bytes: u64) -> u64 {
    let Ok(entries) = std::fs::read_dir(cache_dir) else {
        return 0;
    };
    struct CacheItem {
        bin_path: PathBuf,
        ct_path: PathBuf,
        size: u64,
        mtime: SystemTime,
    }
    let mut items = Vec::new();
    let mut total_bytes = 0u64;
    let now = SystemTime::now();
    for ent in entries.flatten() {
        let path = ent.path();
        let ext = path.extension().and_then(|s| s.to_str());
        let Ok(meta) = ent.metadata() else {
            continue;
        };
        if !meta.is_file() {
            continue;
        }
        let mtime = meta.modified().unwrap_or(SystemTime::UNIX_EPOCH);
        if ext == Some("tmp") {
            if now.duration_since(mtime).unwrap_or_default() > Duration::from_secs(300) {
                let _ = std::fs::remove_file(&path);
            }
            continue;
        }
        if ext != Some("bin") {
            continue;
        }
        let size = meta.len();
        let ct_path = path.with_extension("ct");
        total_bytes = total_bytes.saturating_add(size);
        items.push(CacheItem {
            bin_path: path,
            ct_path,
            size,
            mtime,
        });
    }
    if total_bytes <= max_bytes {
        return total_bytes;
    }
    items.sort_by_key(|it| it.mtime);
    for it in items {
        if total_bytes <= low_water_bytes {
            break;
        }
        if std::fs::remove_file(&it.bin_path).is_ok() {
            let _ = std::fs::remove_file(&it.ct_path);
            total_bytes = total_bytes.saturating_sub(it.size);
        }
    }
    total_bytes
}

fn schedule_media_cache_prune(cache_dir: PathBuf) {
    if CACHE_PRUNE_RUNNING
        .compare_exchange(false, true, Ordering::AcqRel, Ordering::Acquire)
        .is_err()
    {
        return;
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _ = prune_media_cache_dir(&cache_dir, MEDIA_CACHE_MAX_BYTES, MEDIA_CACHE_LOW_WATER_BYTES);
        CACHE_PRUNE_RUNNING.store(false, Ordering::Release);
    });
}

fn media_cache_control(is_immutable_asset: bool) -> &'static str {
    if is_immutable_asset {
        "public, max-age=31536000, immutable"
    } else {
        "private, max-age=604800"
    }
}

fn build_media_http_response(payload: &CachedMediaPayload, is_immutable_asset: bool) -> HttpResponse<Vec<u8>> {
    let mut builder = HttpResponse::builder()
        .status(payload.status)
        .header(header::CONTENT_TYPE, payload.content_type.as_str());
    if payload.status == StatusCode::OK && payload.content_range.is_none() {
        builder = builder.header(header::CACHE_CONTROL, media_cache_control(is_immutable_asset));
    }
    if let Some(ref cr) = payload.content_range {
        builder = builder.header(header::CONTENT_RANGE, cr.as_str());
    }
    if let Some(ref ar) = payload.accept_ranges {
        builder = builder.header("Accept-Ranges", ar.as_str());
    }
    builder
        .body(payload.bytes.as_ref().clone())
        .unwrap_or_else(|_| build_error_response(StatusCode::INTERNAL_SERVER_ERROR, "response build error"))
}

struct InflightGuard {
    map: Arc<Mutex<HashMap<String, broadcast::Sender<Result<CachedMediaPayload, String>>>>>,
    key: String,
}

impl Drop for InflightGuard {
    fn drop(&mut self) {
        if let Ok(mut map) = self.map.lock() {
            map.remove(&self.key);
        }
    }
}

fn build_media_cache_key(base_url: &str, token: &str, rel_with_query: &str) -> String {
    let mut hasher = Sha256::new();
    hasher.update(token.as_bytes());
    let token_hash = format!("{:x}", hasher.finalize());
    format!("{}|{}|{}", base_url, &token_hash[..16], rel_with_query)
}

async fn fetch_media_with_singleflight(
    state: &AppState,
    base_url: &str,
    token: &str,
    rel_with_query: &str,
    range_hdr: Option<&str>,
    cache_key: &str,
) -> Result<CachedMediaPayload, String> {
    if range_hdr.is_none() {
        let (bin_path, ct_path) = cache_paths(&state.cache_dir, cache_key);
        if let (Ok(data), Ok(ct)) = (
            tokio::fs::read(&bin_path).await,
            tokio::fs::read_to_string(&ct_path).await,
        ) {
            let touch_path = bin_path.clone();
            let _ = tokio::task::spawn_blocking(move || {
                if let Ok(f) = std::fs::OpenOptions::new().write(true).open(&touch_path) {
                    let _ = f.set_modified(SystemTime::now());
                }
            });
            let mime = ct.trim();
            return Ok(CachedMediaPayload {
                status: StatusCode::OK,
                content_type: if mime.is_empty() {
                    "application/octet-stream".to_string()
                } else {
                    mime.to_string()
                },
                content_range: None,
                accept_ranges: None,
                bytes: Arc::new(data),
            });
        }
    }

    // Single-flight deduplication for concurrent non-Range requests to the same URL
    let mut inflight_tx: Option<broadcast::Sender<Result<CachedMediaPayload, String>>> = None;
    let mut _inflight_guard: Option<InflightGuard> = None;
    if range_hdr.is_none() {
        let existing_rx = {
            let mut map = state
                .media_inflight
                .lock()
                .map_err(|_| "inflight lock poisoned".to_string())?;
            if let Some(existing_tx) = map.get(cache_key) {
                Some(existing_tx.subscribe())
            } else {
                let (tx, _rx) = broadcast::channel(1);
                map.insert(cache_key.to_string(), tx.clone());
                inflight_tx = Some(tx);
                _inflight_guard = Some(InflightGuard {
                    map: state.media_inflight.clone(),
                    key: cache_key.to_string(),
                });
                None
            }
        };
        if let Some(mut rx) = existing_rx {
            if let Ok(res) = rx.recv().await {
                return res;
            }
            // Leader dropped unexpectedly; fall through and fetch directly
        }
    }

    let fetch_res: Result<CachedMediaPayload, String> = async {
        let _permit = state
            .media_sem
            .clone()
            .acquire_owned()
            .await
            .map_err(|_| "media semaphore closed".to_string())?;

        let target = format!("{}{}", base_url, rel_with_query);
        let mut req = state.client.get(&target).timeout(Duration::from_secs(30));
        if !token.is_empty() {
            req = req.header(AUTHORIZATION, format!("Bearer {}", token));
        }
        if let Some(rng) = range_hdr {
            req = req.header(RANGE, rng);
        }

        let resp = req.send().await.map_err(|e| {
            state.logger.log("warn", "media", &format!("media upstream request failed: {e}"));
            format!("upstream error: {e}")
        })?;
        let status = StatusCode::from_u16(resp.status().as_u16()).unwrap_or(StatusCode::BAD_GATEWAY);
        if status.as_u16() >= 400 {
            let path_only = rel_with_query.split('?').next().unwrap_or(rel_with_query);
            state.logger.log(
                "warn",
                "media",
                &format!("media upstream status={} path={path_only}", status.as_u16()),
            );
        }
        let content_type = resp
            .headers()
            .get(CONTENT_TYPE)
            .and_then(|v| v.to_str().ok())
            .unwrap_or("application/octet-stream")
            .to_string();
        let content_range = resp
            .headers()
            .get(CONTENT_RANGE)
            .and_then(|v| v.to_str().ok())
            .map(|s| s.to_string());
        let accept_ranges = resp
            .headers()
            .get(ACCEPT_RANGES)
            .and_then(|v| v.to_str().ok())
            .map(|s| s.to_string());

        let bytes = resp
            .bytes()
            .await
            .map_err(|e| format!("read media body failed: {e}"))?
            .to_vec();

        if status == StatusCode::OK
            && range_hdr.is_none()
            && !bytes.is_empty()
            && bytes.len() <= MEDIA_CACHE_MAX_ENTRY_BYTES
        {
            let (bin_path, ct_path) = cache_paths(&state.cache_dir, cache_key);
            let _ = tokio::fs::create_dir_all(&state.cache_dir).await;
            let pid = std::process::id();
            let seq = CACHE_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
            let bin_tmp = PathBuf::from(format!("{}.{}.{}.tmp", bin_path.display(), pid, seq));
            let ct_tmp = PathBuf::from(format!("{}.{}.{}.tmp", ct_path.display(), pid, seq));
            if tokio::fs::write(&bin_tmp, &bytes).await.is_ok()
                && tokio::fs::write(&ct_tmp, &content_type).await.is_ok()
                && tokio::fs::rename(&bin_tmp, &bin_path).await.is_ok()
                && tokio::fs::rename(&ct_tmp, &ct_path).await.is_ok()
            {
                if CACHE_WRITE_COUNT.fetch_add(1, Ordering::Relaxed) % MEDIA_CACHE_PRUNE_INTERVAL == 0 {
                    schedule_media_cache_prune(state.cache_dir.clone());
                }
            } else {
                let _ = tokio::fs::remove_file(&bin_tmp).await;
                let _ = tokio::fs::remove_file(&ct_tmp).await;
            }
        }

        Ok(CachedMediaPayload {
            status,
            content_type,
            content_range,
            accept_ranges,
            bytes: Arc::new(bytes),
        })
    }
    .await;

    drop(_inflight_guard);
    if let Some(tx) = inflight_tx {
        let _ = tx.send(fetch_res.clone());
    }

    fetch_res
}

fn handle_media_protocol(
    app: &AppHandle,
    request: HttpRequest<Vec<u8>>,
    responder: tauri::UriSchemeResponder,
) {
    let state = app.state::<AppState>().inner().clone();
    let uri_path = request.uri().path().to_string();
    let uri_query = request.uri().query().map(|q| q.to_string());
    let range_hdr = request
        .headers()
        .get(RANGE)
        .and_then(|v| v.to_str().ok())
        .map(|s| s.to_string());

    if !is_valid_media_request_path(&uri_path, uri_query.as_deref()) {
        responder.respond(build_error_response(StatusCode::BAD_REQUEST, "invalid media path"));
        return;
    }

    let (base_url, token) = match read_connection_snapshot(&state) {
        Ok(pair) => pair,
        Err(err) => {
            responder.respond(build_error_response(StatusCode::UNAUTHORIZED, &err));
            return;
        }
    };

    let rel_with_query = match uri_query {
        Some(ref q) if !q.is_empty() => format!("{}?{}", uri_path, q),
        _ => uri_path.clone(),
    };
    let is_immutable_asset = uri_path.starts_with("/api/media/asset/");
    let cache_key = build_media_cache_key(&base_url, &token, &rel_with_query);

    tauri::async_runtime::spawn(async move {
        match fetch_media_with_singleflight(
            &state,
            &base_url,
            &token,
            &rel_with_query,
            range_hdr.as_deref(),
            &cache_key,
        )
        .await
        {
            Ok(payload) => responder.respond(build_media_http_response(&payload, is_immutable_asset)),
            Err(err) => responder.respond(build_error_response(StatusCode::BAD_GATEWAY, &err)),
        }
    });
}

fn show_main_window(app: &AppHandle) {
    if let Some(win) = app.get_webview_window("main") {
        let _ = win.show();
        let _ = win.unminimize();
        let _ = win.set_focus();
    }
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
            load_desktop_config,
            save_desktop_config,
            set_active_connection,
            desktop_probe_server,
            desktop_http_request,
            desktop_download_file,
            desktop_open_external,
            desktop_set_badge,
            desktop_is_fullscreen,
            desktop_get_app_version,
            desktop_set_theme,
            desktop_read_logs,
            desktop_save_text_file,
            desktop_take_pending_deep_link,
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
    fn test_is_valid_api_relative_path() {
        assert!(is_valid_api_relative_path("/api/feeds"));
        assert!(is_valid_api_relative_path("/api/entries?scope=all"));
        assert!(is_valid_api_relative_path("/api/entries?q=https://example.com"));
        assert!(is_valid_api_relative_path("/api/entries?q=foo..bar"));
        assert!(!is_valid_api_relative_path("/api/feeds\r\nX-Injected: 1"));
        assert!(!is_valid_api_relative_path("//evil.com/api/feeds"));
        assert!(!is_valid_api_relative_path("/api/../etc/passwd"));
        assert!(!is_valid_api_relative_path("/api/../../etc/passwd?a=1"));
        assert!(!is_valid_api_relative_path("https://evil.com/api/feeds"));
    }

    #[test]
    fn test_is_valid_media_request_path() {
        assert!(is_valid_media_request_path(
            "/api/media/proxy",
            Some("url=https%3A%2F%2Fexample.com%2Fa.png")
        ));
        assert!(!is_valid_media_request_path("/api/media/proxy", Some("ref=only")));
        let valid_hash = "a".repeat(64);
        assert!(is_valid_media_request_path(
            &format!("/api/media/asset/aa/{}.png", valid_hash),
            None
        ));
        assert!(is_valid_media_request_path(
            &format!("/api/media/asset/feed-11_美团_技术团队/{}.png", valid_hash),
            Some("thumb=1")
        ));
        assert!(is_valid_media_request_path(
            &format!("/api/media/asset/feed-11_%E7%BE%8E%E5%9B%A2/{}.jpg", valid_hash),
            Some("thumb=1")
        ));
        assert!(is_valid_media_request_path(
            &format!("/api/media/asset/feed-42/{}.webp", valid_hash),
            None
        ));
        assert!(!is_valid_media_request_path(
            &format!("/api/media/asset/feed-11_a+b/{}.png", valid_hash),
            None
        ));
        assert!(!is_valid_media_request_path(
            &format!("/api/media/asset/feed-11_a%2Fb/{}.png", valid_hash),
            None
        ));
        assert!(!is_valid_media_request_path(
            &format!("/api/media/asset/../{}.png", valid_hash),
            None
        ));
        assert!(!is_valid_media_request_path("/api/feeds", None));
    }

    #[test]
    fn test_prune_media_cache_dir_lru_eviction() {
        let dir = std::env::temp_dir().join(format!("feedweir-cache-prune-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        for i in 0..4u8 {
            let bin = dir.join(format!("item_{i}.bin"));
            let ct = dir.join(format!("item_{i}.ct"));
            std::fs::write(&bin, vec![i; 100]).unwrap();
            std::fs::write(&ct, b"image/png").unwrap();
            std::thread::sleep(Duration::from_millis(20));
        }
        let remaining = prune_media_cache_dir(&dir, 250, 200);
        assert!(remaining <= 200, "remaining bytes {remaining} should be <= 200");
        assert!(!dir.join("item_0.bin").exists());
        assert!(!dir.join("item_0.ct").exists());
        assert!(!dir.join("item_1.bin").exists());
        assert!(dir.join("item_2.bin").exists());
        assert!(dir.join("item_3.bin").exists());
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[test]
    fn test_encode_desktop_http_frame_roundtrip() {
        let payload = r#"{"hello":"世界"}"#.as_bytes();
        let frame = encode_desktop_http_frame(
            200,
            "application/json; charset=utf-8",
            "abcd1234",
            "",
            "",
            payload,
        )
        .unwrap();
        let header_len = u32::from_be_bytes(frame[0..4].try_into().unwrap()) as usize;
        let hdr: serde_json::Value = serde_json::from_slice(&frame[4..4 + header_len]).unwrap();
        assert_eq!(hdr["status"], 200);
        assert_eq!(hdr["contentType"], "application/json; charset=utf-8");
        assert_eq!(hdr["requestId"], "abcd1234");
        assert!(hdr.get("exportTruncated").is_none());
        assert!(hdr.get("contentDisposition").is_none());
        assert_eq!(&frame[4 + header_len..], payload);

        let md_payload = "# 标题".as_bytes();
        let md_frame = encode_desktop_http_frame(
            200,
            "text/markdown; charset=utf-8",
            "req99",
            "true",
            r#"attachment; filename="feedweir-highlights.md""#,
            md_payload,
        )
        .unwrap();
        let md_hlen = u32::from_be_bytes(md_frame[0..4].try_into().unwrap()) as usize;
        let md_hdr: serde_json::Value = serde_json::from_slice(&md_frame[4..4 + md_hlen]).unwrap();
        assert_eq!(md_hdr["exportTruncated"], "true");
        assert_eq!(
            md_hdr["contentDisposition"],
            r#"attachment; filename="feedweir-highlights.md""#
        );
        assert_eq!(&md_frame[4 + md_hlen..], md_payload);
    }

    #[test]
    fn test_desktop_logger_redact_and_rotate() {
        let redacted = redact_log_text(
            r#"error sending request for url (https://user:pw1@rss.example.com/api/media/proxy?url=http://a&sig=sigsecret) socks5h://u:p@proxy.local:1080/x header Bearer standalone123 "Authorization": "Bearer abcdef" {"password":"myjsonpass","api_key":"k123"} authorization: tokspace token=xyz password=mysecretval"#,
        );
        for leaked in [
            "pw1",
            "sigsecret",
            "u:p@",
            "standalone123",
            "abcdef",
            "myjsonpass",
            "k123",
            "tokspace",
            "xyz",
            "mysecretval",
        ] {
            assert!(!redacted.contains(leaked), "leaked {leaked} in: {redacted}");
        }
        assert!(redacted.contains("https://rss.example.com"));
        assert!(redacted.contains("socks5h://proxy.local:1080"));
        assert!(redacted.contains("Bearer [REDACTED]"));
        assert!(redacted.contains(r#""Authorization":"[REDACTED]""#));
        assert!(redacted.contains(r#""password":"[REDACTED]""#));
        assert!(redacted.contains("password=[REDACTED]"));

        let dir = std::env::temp_dir().join(format!("feedweir-log-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        let logger = DesktopLogger::new(dir.clone(), 160, 2);
        logger.log("warn", "http", "Authorization: Bearer never-leak-in-file token=xyz");
        let before_rot = logger.read_tail(10, 16 * 1024);
        assert!(!before_rot.contains("never-leak-in-file"));
        assert!(!before_rot.contains("xyz"));
        assert!(before_rot.contains("Authorization:[REDACTED]"));
        for i in 0..8 {
            logger.log("info", "app", &format!("rotation test line number {i} padding-payload"));
        }
        let tail = logger.read_tail(50, 16 * 1024);
        assert!(dir.join(format!("{LOG_FILE_NAME}.1")).exists());
        assert!(tail.contains("rotation test line number 7"));
        let _ = std::fs::remove_dir_all(&dir);
    }

    #[tokio::test]
    async fn test_media_single_flight_and_semaphore() {
        use std::sync::atomic::AtomicUsize;
        use tokio::io::AsyncReadExt;
        let hits = Arc::new(AtomicUsize::new(0));
        let hits_srv = hits.clone();
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move {
            while let Ok((mut sock, _)) = listener.accept().await {
                let h = hits_srv.clone();
                tokio::spawn(async move {
                    let mut buf = [0u8; 2048];
                    let n = sock.read(&mut buf).await.unwrap_or(0);
                    let req_text = String::from_utf8_lossy(&buf[..n]);
                    h.fetch_add(1, Ordering::SeqCst);
                    if req_text.contains("/bad") {
                        let resp = "HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/plain\r\nContent-Length: 3\r\nConnection: close\r\n\r\nbad";
                        let _ = sock.write_all(resp.as_bytes()).await;
                        return;
                    }
                    if req_text.to_ascii_lowercase().contains("range: bytes=0-2") {
                        let resp = "HTTP/1.1 206 Partial Content\r\nContent-Type: audio/mpeg\r\nContent-Range: bytes 0-2/7\r\nAccept-Ranges: bytes\r\nContent-Length: 3\r\nConnection: close\r\n\r\nPNG";
                        let _ = sock.write_all(resp.as_bytes()).await;
                        return;
                    }
                    tokio::time::sleep(Duration::from_millis(60)).await;
                    let body = b"PNGDATA";
                    let resp = format!(
                        "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\nContent-Length: {}\r\nConnection: close\r\n\r\n",
                        body.len()
                    );
                    let _ = sock.write_all(resp.as_bytes()).await;
                    let _ = sock.write_all(body).await;
                });
            }
        });

        let cache_dir = std::env::temp_dir().join(format!("feedweir-sf-test-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&cache_dir);
        let state = AppState {
            connection: Arc::new(RwLock::new(ActiveConnection::default())),
            client: reqwest::Client::builder().no_proxy().build().unwrap(),
            cache_dir: cache_dir.clone(),
            logger: DesktopLogger::new(cache_dir.join("logs"), LOG_MAX_BYTES, LOG_MAX_BACKUPS),
            media_sem: Arc::new(Semaphore::new(2)),
            media_inflight: Arc::new(Mutex::new(HashMap::new())),
            close_to_tray: Arc::new(AtomicBool::new(true)),
            quitting: Arc::new(AtomicBool::new(false)),
            pending_deep_link: Arc::new(Mutex::new(None)),
        };
        let base = format!("http://{addr}");
        let rel = "/api/media/proxy?url=https://a.test/1.png";
        let key_u1 = build_media_cache_key(&base, "user-token-1", rel);
        let key_u2 = build_media_cache_key(&base, "user-token-2", rel);
        assert_ne!(key_u1, key_u2);

        let (r1, r2, r3) = tokio::join!(
            fetch_media_with_singleflight(&state, &base, "user-token-1", rel, None, &key_u1),
            fetch_media_with_singleflight(&state, &base, "user-token-1", rel, None, &key_u1),
            fetch_media_with_singleflight(&state, &base, "user-token-1", rel, None, &key_u1)
        );
        assert_eq!(r1.unwrap().bytes.as_slice(), b"PNGDATA");
        assert_eq!(r2.unwrap().bytes.as_slice(), b"PNGDATA");
        assert_eq!(r3.unwrap().bytes.as_slice(), b"PNGDATA");
        assert_eq!(hits.load(Ordering::SeqCst), 1, "expected 3 concurrent identical requests to deduplicate into 1 upstream hit");
        assert!(state.media_inflight.lock().unwrap().is_empty());

        // Fourth request for same user should hit disk cache with 0 additional upstream requests
        let r4 = fetch_media_with_singleflight(&state, &base, "user-token-1", rel, None, &key_u1).await.unwrap();
        assert_eq!(r4.bytes.as_slice(), b"PNGDATA");
        assert_eq!(hits.load(Ordering::SeqCst), 1);

        // Second user token on same server must NOT reuse first user's cache entry
        let r_u2 = fetch_media_with_singleflight(&state, &base, "user-token-2", rel, None, &key_u2).await.unwrap();
        assert_eq!(r_u2.bytes.as_slice(), b"PNGDATA");
        assert_eq!(hits.load(Ordering::SeqCst), 2);

        // Upstream 502 must NOT be persisted to disk cache and must clean inflight entry
        let bad_rel = "/api/media/proxy?url=https://a.test/bad";
        let bad_key = build_media_cache_key(&base, "user-token-1", bad_rel);
        let bad_res = fetch_media_with_singleflight(&state, &base, "user-token-1", bad_rel, None, &bad_key).await.unwrap();
        assert_eq!(bad_res.status, StatusCode::BAD_GATEWAY);
        let (bad_bin, _) = cache_paths(&state.cache_dir, &bad_key);
        assert!(!bad_bin.exists());
        assert!(state.media_inflight.lock().unwrap().is_empty());

        // Range request must bypass disk cache, preserve 206 + Content-Range, and emit no-store cache header
        let range_res = fetch_media_with_singleflight(&state, &base, "user-token-1", rel, Some("bytes=0-2"), &key_u1).await.unwrap();
        assert_eq!(range_res.status, StatusCode::PARTIAL_CONTENT);
        assert_eq!(range_res.content_range.as_deref(), Some("bytes 0-2/7"));
        assert_eq!(range_res.bytes.as_slice(), b"PNG");
        let http_range = build_media_http_response(&range_res, true);
        assert_eq!(http_range.headers().get(header::CACHE_CONTROL), None);

        let _ = std::fs::remove_dir_all(&cache_dir);
    }

    #[test]
    fn test_is_safe_external_url() {
        assert!(is_safe_external_url("https://example.com/post"));
        assert!(is_safe_external_url("http://192.168.1.1:8080/"));
        assert!(!is_safe_external_url("file:///etc/passwd"));
        assert!(!is_safe_external_url("javascript:alert(1)"));
    }

    async fn spawn_mock_http_server(
        delay_ms: u64,
        status_line: &'static str,
        body: &'static str,
    ) -> String {
        use tokio::io::AsyncReadExt;
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let addr = listener.local_addr().unwrap();
        tokio::spawn(async move {
            if let Ok((mut sock, _)) = listener.accept().await {
                let mut buf = [0u8; 4096];
                let n = sock.read(&mut buf).await.unwrap_or(0);
                let req_text = String::from_utf8_lossy(&buf[..n]).to_string();
                if delay_ms > 0 {
                    tokio::time::sleep(Duration::from_millis(delay_ms)).await;
                }
                let payload = if body == "__ECHO_HEADERS__" {
                    req_text
                } else {
                    body.to_string()
                };
                let resp = format!(
                    "HTTP/1.1 {status_line}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{payload}",
                    payload.len()
                );
                let _ = sock.write_all(resp.as_bytes()).await;
                let _ = sock.shutdown().await;
            }
        });
        format!("http://{}", addr)
    }

    #[tokio::test]
    async fn test_probe_concurrent_local_priority_and_fallback() {
        let client = reqwest::Client::builder().no_proxy().build().unwrap();
        // Remote responds immediately (0ms), local responds slower (60ms) -> local MUST still win!
        let local_ok = spawn_mock_http_server(60, "200 OK", r#"{"app":"feedweir","status":"ok"}"#).await;
        let remote_ok = spawn_mock_http_server(0, "200 OK", r#"{"app":"feedweir","status":"ok"}"#).await;
        let res = probe_server_endpoints(&client, &local_ok, &remote_ok).await.unwrap();
        assert_eq!(res.source, "local");
        assert_eq!(res.url, local_ok);

        // Local is not FeedWeir -> must reject and fall back to valid remote
        let bad_local = spawn_mock_http_server(0, "200 OK", r#"{"app":"other"}"#).await;
        let remote_ok_2 = spawn_mock_http_server(0, "200 OK", r#"{"app":"feedweir","status":"ok"}"#).await;
        let fallback = probe_server_endpoints(&client, &bad_local, &remote_ok_2).await.unwrap();
        assert_eq!(fallback.source, "remote");
        assert_eq!(fallback.url, remote_ok_2);
    }

    #[tokio::test]
    async fn test_forward_api_request_strips_spoofed_headers_and_injects_bearer() {
        let client = reqwest::Client::builder().no_proxy().build().unwrap();
        let mock_url = spawn_mock_http_server(0, "200 OK", "__ECHO_HEADERS__").await;
        let mut hdrs = HashMap::new();
        hdrs.insert("Authorization".to_string(), "Bearer evil".to_string());
        hdrs.insert("Cookie".to_string(), "feedweir_session=hijack".to_string());
        hdrs.insert("X-Custom".to_string(), "kept".to_string());
        let resp = forward_api_request(
            &client,
            &mock_url,
            "real-token-123",
            DesktopHttpRequest {
                path: "/api/entries?q=https://example.com".to_string(),
                method: "GET".to_string(),
                headers: Some(hdrs),
                body: None,
                upload_file: None,
            },
        )
        .await
        .unwrap();
        assert_eq!(resp.status, 200);
        let lower = resp.body.to_ascii_lowercase();
        assert!(lower.contains("authorization: bearer real-token-123"));
        assert!(!lower.contains("evil"));
        assert!(!lower.contains("feedweir_session=hijack"));
        assert!(lower.contains("x-custom: kept"));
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

    #[test]
    fn test_sanitize_deep_link_url() {
        assert_eq!(
            sanitize_deep_link_url("feedweir://open?type=entry&u=https%3A%2F%2Fexample.com%2Fp"),
            Some("feedweir://open?type=entry&u=https%3A%2F%2Fexample.com%2Fp".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("https://rss.example.com/open?type=feed&f=https%3A%2F%2Fexample.com%2Frss"),
            Some("https://rss.example.com/open?type=feed&f=https%3A%2F%2Fexample.com%2Frss".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("feedweir://post/2524?p=42"),
            Some("feedweir://post/2524?p=42".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("feedweir://feed/84"),
            Some("feedweir://feed/84".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("feedweir://s/k9x2mQp3"),
            Some("feedweir://s/k9x2mQp3".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("https://rss.example.com/s/k9x2mQp3"),
            Some("https://rss.example.com/s/k9x2mQp3".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("https://rss.example.com/post/2524?p=42"),
            Some("https://rss.example.com/post/2524?p=42".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("feedweir://post/p0a7Kp2m9Xq?p=42"),
            Some("feedweir://post/p0a7Kp2m9Xq?p=42".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("feedweir://feed/f9m4Nq8vR2a"),
            Some("feedweir://feed/f9m4Nq8vR2a".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("https://rss.example.com/post/p0a7Kp2m9Xq"),
            Some("https://rss.example.com/post/p0a7Kp2m9Xq".to_string())
        );
        assert_eq!(
            sanitize_deep_link_url("https://rss.example.com/feeds/f9m4Nq8vR2a"),
            Some("https://rss.example.com/feeds/f9m4Nq8vR2a".to_string())
        );
        assert_eq!(sanitize_deep_link_url("feedweir://post/x0a7Kp2m9Xq"), None);
        assert_eq!(sanitize_deep_link_url("feedweir://feed/p0a7Kp2m9Xq"), None);
        assert_eq!(sanitize_deep_link_url("feedweir://s/bad!"), None);
        assert_eq!(sanitize_deep_link_url("feedweir://post/abc"), None);
        assert_eq!(sanitize_deep_link_url("https://rss.example.com/s/short"), None);
        assert_eq!(sanitize_deep_link_url("javascript:alert(1)"), None);
        assert_eq!(sanitize_deep_link_url("feedweir://open?u=1\r\nX:2"), None);
        assert_eq!(sanitize_deep_link_url("https://rss.example.com/not-open?u=1"), None);
        let huge = format!("feedweir://open?u={}", "a".repeat(4200));
        assert_eq!(sanitize_deep_link_url(&huge), None);
    }
}
