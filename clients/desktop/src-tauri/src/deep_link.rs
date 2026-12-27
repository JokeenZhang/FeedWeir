use crate::tray::show_main_window;
use crate::AppState;
use tauri::{AppHandle, Manager, State};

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

pub(crate) fn sanitize_deep_link_url(raw: &str) -> Option<String> {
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

pub(crate) fn dispatch_or_queue_deep_link(app: &AppHandle, raw: &str) {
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
pub(crate) fn desktop_take_pending_deep_link(state: State<'_, AppState>) -> Option<String> {
    state.pending_deep_link.lock().ok()?.take()
}


#[cfg(test)]
mod tests {
    use super::*;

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
