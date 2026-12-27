use crate::config::{normalize_server_url, read_connection_snapshot};
use crate::AppState;
use base64::Engine;
use reqwest::header::{AUTHORIZATION, CONTENT_TYPE};
use reqwest::multipart::{Form, Part};
use reqwest::Method;
use serde::{Deserialize, Serialize};
use std::collections::HashMap;
use std::time::{Duration, Instant};
use tauri::State;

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
pub(crate) async fn desktop_probe_server(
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
pub(crate) async fn desktop_http_request(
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


#[cfg(test)]
mod tests {
    use super::*;
    use tokio::io::AsyncWriteExt;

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
}
