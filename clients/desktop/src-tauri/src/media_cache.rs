use crate::config::read_connection_snapshot;
use crate::AppState;
use reqwest::header::{ACCEPT_RANGES, AUTHORIZATION, CONTENT_RANGE, CONTENT_TYPE, RANGE};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime};
use tauri::http::{header, Request as HttpRequest, Response as HttpResponse, StatusCode};
use tauri::{AppHandle, Manager};
use tokio::sync::broadcast;

pub(crate) const MEDIA_CONCURRENCY_LIMIT: usize = 8;
const MEDIA_CACHE_MAX_BYTES: u64 = 256 * 1024 * 1024;
const MEDIA_CACHE_LOW_WATER_BYTES: u64 = 200 * 1024 * 1024;
const MEDIA_CACHE_MAX_ENTRY_BYTES: usize = 15 * 1024 * 1024;
const MEDIA_CACHE_PRUNE_INTERVAL: u64 = 32;
pub(crate) static CACHE_TMP_SEQ: AtomicU64 = AtomicU64::new(0);
static CACHE_WRITE_COUNT: AtomicU64 = AtomicU64::new(0);
static CACHE_PRUNE_RUNNING: AtomicBool = AtomicBool::new(false);

#[derive(Debug, Clone)]
pub(crate) struct CachedMediaPayload {
    status: StatusCode,
    content_type: String,
    content_range: Option<String>,
    accept_ranges: Option<String>,
    bytes: Arc<Vec<u8>>,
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

pub(crate) fn schedule_media_cache_prune(cache_dir: PathBuf) {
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

pub(crate) fn handle_media_protocol(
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


#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::ActiveConnection;
    use crate::logger::{DesktopLogger, LOG_MAX_BACKUPS, LOG_MAX_BYTES};
    use std::collections::HashMap;
    use std::sync::{Mutex, RwLock};
    use tokio::io::AsyncWriteExt;
    use tokio::sync::Semaphore;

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
}
