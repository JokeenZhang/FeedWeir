use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use std::time::SystemTime;

pub(crate) const LOG_FILE_NAME: &str = "feedweir-desktop.log";
pub(crate) const LOG_MAX_BYTES: u64 = 5 * 1024 * 1024;
pub(crate) const LOG_MAX_BACKUPS: usize = 3;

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
pub(crate) struct DesktopLogger {
    inner: Arc<Mutex<DesktopLoggerInner>>,
}

struct DesktopLoggerInner {
    path: PathBuf,
    max_bytes: u64,
    max_backups: usize,
}

impl DesktopLogger {
    pub(crate) fn new(log_dir: PathBuf, max_bytes: u64, max_backups: usize) -> Self {
        let _ = std::fs::create_dir_all(&log_dir);
        Self {
            inner: Arc::new(Mutex::new(DesktopLoggerInner {
                path: log_dir.join(LOG_FILE_NAME),
                max_bytes,
                max_backups: max_backups.max(1),
            })),
        }
    }

    pub(crate) fn log(&self, level: &str, scope: &str, msg: &str) {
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

    pub(crate) fn read_tail(&self, max_lines: usize, max_bytes: usize) -> String {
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

#[cfg(test)]
mod tests {
    use super::*;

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
}
