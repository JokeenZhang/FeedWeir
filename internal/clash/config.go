package clash

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

const (
	SettingClashEnabled       = "clash_enabled"
	SettingClashSubURL        = "clash_subscription_url"
	SettingClashIntervalHours = "clash_update_interval_hours"
	SettingClashSelectedNode  = "clash_selected_node"
	SettingClashMode          = "clash_mode"
	SettingClashRouteAll      = "clash_route_all"
	SettingClashDirectRules   = "clash_direct_rules"
	SettingClashProxyRules    = "clash_proxy_rules"

	ModeRule   = "rule"
	ModeGlobal = "global"
	ModeDirect = "direct"

	defaultIntervalHours = 12
	minIntervalHours     = 1
	maxIntervalHours     = 168
	maxCustomRules       = 200
	defaultDelayTestURL  = "https://cp.cloudflare.com/generate_204"
	maxUnexpectedRetries = 3

	cnRulesSeedDir          = "/usr/local/share/feedweir/rules"
	cnDomainRulePrimaryURL  = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geosite/cn.mrs"
	cnDomainRuleBackupURL   = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs"
	cnIPRulePrimaryURL      = "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@meta/geo/geoip/cn.mrs"
	cnIPRuleBackupURL       = "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/cn.mrs"
	defaultReleaseLatestURL = "https://api.github.com/repos/MetaCubeX/mihomo/releases/latest"
)

// Config represents persisted built-in Clash settings.
type Config struct {
	Enabled             bool
	SubscriptionURL     string
	UpdateIntervalHours int
	SelectedNode        string
	Mode                string
	RouteAll            bool
	DirectRules         string
	ProxyRules          string
}

// ConfigPatch holds partial configuration updates from the admin API.
type ConfigPatch struct {
	Enabled             *bool   `json:"enabled"`
	SubscriptionURL     *string `json:"subscription_url"`
	UpdateIntervalHours *int    `json:"update_interval_hours"`
	SelectedNode        *string `json:"selected_node"`
	Mode                *string `json:"mode"`
	RouteAll            *bool   `json:"route_all"`
	DirectRules         *string `json:"direct_rules"`
	ProxyRules          *string `json:"proxy_rules"`
}

// NodeInfo describes a proxy node reported by the Mihomo controller API.
type NodeInfo struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Delay int    `json:"delay"`
}

// Status describes runtime state, binary detection, and node inventory for built-in Clash.
type Status struct {
	Enabled             bool       `json:"enabled"`
	Running             bool       `json:"running"`
	BinaryFound         bool       `json:"binary_found"`
	BinaryPath          string     `json:"binary_path,omitempty"`
	Version             string     `json:"version,omitempty"`
	SubscriptionURL     string     `json:"subscription_url"`
	UpdateIntervalHours int        `json:"update_interval_hours"`
	Mode                string     `json:"mode"`
	RouteAll            bool       `json:"route_all"`
	DirectRules         string     `json:"direct_rules"`
	ProxyRules          string     `json:"proxy_rules"`
	CNRulesReady        bool       `json:"cn_rules_ready"`
	ProxyURL            string     `json:"proxy_url,omitempty"`
	SelectedNode        string     `json:"selected_node"`
	ActiveNode          string     `json:"active_node,omitempty"`
	Nodes               []NodeInfo `json:"nodes"`
	LastUpdatedAt       string     `json:"last_updated_at,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
}

var (
	// ErrInvalidConfig indicates caller-supplied Clash settings failed validation.
	ErrInvalidConfig = errors.New("invalid clash configuration")
	// ErrNotRunning indicates an operation requires built-in Clash to be enabled and running.
	ErrNotRunning = errors.New("clash service is not running")
	// ErrUnsupportedPlatform indicates automatic Mihomo binary install is unavailable for this OS/arch.
	ErrUnsupportedPlatform = errors.New("unsupported platform for automatic binary installation")
	// ErrServiceClosed indicates the Clash service is shutting down.
	ErrServiceClosed = errors.New("clash service is closed")
)

type sentinelError struct {
	sentinel error
	msg      string
}

func (e *sentinelError) Error() string { return e.msg }
func (e *sentinelError) Unwrap() error { return e.sentinel }

func wrapSentinel(sentinel error, msg string) error {
	return &sentinelError{sentinel: sentinel, msg: msg}
}

type controllerEndpoint struct {
	apiPort int
	secret  string
}

type renderConfigParams struct {
	mixedPort      int
	ep             controllerEndpoint
	subURL         string
	intervalHours  int
	mode           string
	directRules    []string
	proxyRules     []string
	includeCNRules bool
}

// ValidateSubscriptionURL checks that raw is a valid http:// or https:// URL without control characters.
func ValidateSubscriptionURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接不能为空")
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接包含非法控制字符")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", &sentinelError{sentinel: ErrInvalidConfig, msg: fmt.Sprintf("订阅链接格式无效: %v", err)}
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接仅支持 http:// 或 https://")
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", wrapSentinel(ErrInvalidConfig, "订阅链接缺少域名或主机")
	}
	return trimmed, nil
}

func clampIntervalHours(h int) int {
	if h <= 0 {
		return defaultIntervalHours
	}
	if h < minIntervalHours {
		return minIntervalHours
	}
	if h > maxIntervalHours {
		return maxIntervalHours
	}
	return h
}

// NormalizeMode validates and normalizes built-in Clash routing mode (`rule`, `global`, or `direct`).
func NormalizeMode(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ModeRule, nil
	}
	switch trimmed {
	case ModeRule, ModeGlobal, ModeDirect:
		return trimmed, nil
	default:
		return "", wrapSentinel(ErrInvalidConfig, "代理模式仅支持 rule / global / direct")
	}
}

func isValidRuleDomain(d string) bool {
	if len(d) == 0 || len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	labels := strings.Split(d, ".")
	for _, lbl := range labels {
		if len(lbl) == 0 || len(lbl) > 63 {
			return false
		}
		if lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// NormalizeCustomRules validates and normalizes newline-separated domains, IPs, or CIDRs.
func NormalizeCustomRules(raw string) (string, []string, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	tokens := make([]string, 0, len(lines))
	seen := make(map[string]bool)
	for _, line := range lines {
		entry := strings.TrimSpace(line)
		if entry == "" || strings.HasPrefix(entry, "#") {
			continue
		}
		if len(tokens) >= maxCustomRules {
			return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则最多支持 %d 条", maxCustomRules))
		}
		if strings.ContainsAny(entry, " \t\r\n\x00'\",\\;") {
			return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
		}
		var norm string
		if _, ipNet, err := net.ParseCIDR(entry); err == nil && ipNet != nil {
			norm = ipNet.String()
		} else if ip := net.ParseIP(entry); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				norm = v4.String() + "/32"
			} else {
				norm = ip.String() + "/128"
			}
		} else {
			if strings.Contains(entry, ":") {
				return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
			}
			dom := strings.ToLower(strings.TrimPrefix(entry, "."))
			if !isValidRuleDomain(dom) {
				return "", nil, wrapSentinel(ErrInvalidConfig, fmt.Sprintf("自定义分流规则格式无效: %s", entry))
			}
			norm = dom
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		tokens = append(tokens, norm)
	}
	return strings.Join(tokens, "\n"), tokens, nil
}

func formatCustomRuleLine(tok, target string) string {
	if _, ipNet, err := net.ParseCIDR(tok); err == nil && ipNet != nil {
		if ipNet.IP.To4() != nil {
			return fmt.Sprintf("  - IP-CIDR,%s,%s,no-resolve\n", ipNet.String(), target)
		}
		return fmt.Sprintf("  - IP-CIDR6,%s,%s,no-resolve\n", ipNet.String(), target)
	}
	return fmt.Sprintf("  - DOMAIN-SUFFIX,%s,%s\n", tok, target)
}

func renderConfigYAML(p renderConfigParams) (string, error) {
	cleanURL, err := ValidateSubscriptionURL(p.subURL)
	if err != nil {
		return "", err
	}
	normMode, err := NormalizeMode(p.mode)
	if err != nil {
		return "", err
	}
	intervalSec := clampIntervalHours(p.intervalHours) * 3600
	urlJSON, err := json.Marshal(cleanURL)
	if err != nil {
		return "", err
	}
	secretJSON, err := json.Marshal(p.ep.secret)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "mixed-port: %d\n", p.mixedPort)
	b.WriteString("allow-lan: false\n")
	b.WriteString("bind-address: 127.0.0.1\n")
	fmt.Fprintf(&b, "mode: %s\n", normMode)
	b.WriteString("log-level: warning\n")
	b.WriteString("ipv6: false\n")
	b.WriteString("find-process-mode: off\n")
	b.WriteString("profile:\n")
	b.WriteString("  store-selected: false\n")
	b.WriteString("  store-fake-ip: false\n")
	fmt.Fprintf(&b, "external-controller: 127.0.0.1:%d\n", p.ep.apiPort)
	fmt.Fprintf(&b, "secret: %s\n", string(secretJSON))
	b.WriteString("proxy-providers:\n")
	b.WriteString("  sub:\n")
	b.WriteString("    type: http\n")
	fmt.Fprintf(&b, "    url: %s\n", string(urlJSON))
	fmt.Fprintf(&b, "    interval: %d\n", intervalSec)
	b.WriteString("    path: ./providers/sub.yaml\n")
	b.WriteString("    header:\n")
	b.WriteString("      User-Agent:\n")
	b.WriteString("        - \"clash-verge/v2.2.3\"\n")
	b.WriteString("    health-check:\n")
	b.WriteString("      enable: true\n")
	fmt.Fprintf(&b, "      url: %q\n", defaultDelayTestURL)
	b.WriteString("      interval: 1800\n")
	b.WriteString("      lazy: true\n")
	b.WriteString("proxy-groups:\n")
	b.WriteString("  - name: AUTO\n")
	b.WriteString("    type: url-test\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	fmt.Fprintf(&b, "    url: %q\n", defaultDelayTestURL)
	b.WriteString("    interval: 1800\n")
	b.WriteString("    lazy: true\n")
	b.WriteString("    tolerance: 50\n")
	b.WriteString("  - name: FALLBACK\n")
	b.WriteString("    type: fallback\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	fmt.Fprintf(&b, "    url: %q\n", defaultDelayTestURL)
	b.WriteString("    interval: 1800\n")
	b.WriteString("    lazy: true\n")
	b.WriteString("  - name: PROXY\n")
	b.WriteString("    type: select\n")
	b.WriteString("    proxies:\n")
	b.WriteString("      - AUTO\n")
	b.WriteString("      - FALLBACK\n")
	b.WriteString("      - DIRECT\n")
	b.WriteString("    use:\n")
	b.WriteString("      - sub\n")
	if p.includeCNRules {
		b.WriteString("rule-providers:\n")
		b.WriteString("  cn_domain:\n")
		b.WriteString("    type: http\n")
		b.WriteString("    behavior: domain\n")
		b.WriteString("    format: mrs\n")
		fmt.Fprintf(&b, "    url: %q\n", cnDomainRulePrimaryURL)
		b.WriteString("    path: ./rules/geosite-cn.mrs\n")
		b.WriteString("    interval: 86400\n")
		b.WriteString("  cn_ip:\n")
		b.WriteString("    type: http\n")
		b.WriteString("    behavior: ipcidr\n")
		b.WriteString("    format: mrs\n")
		fmt.Fprintf(&b, "    url: %q\n", cnIPRulePrimaryURL)
		b.WriteString("    path: ./rules/geoip-cn.mrs\n")
		b.WriteString("    interval: 86400\n")
	}
	b.WriteString("rules:\n")
	for _, tok := range p.directRules {
		b.WriteString(formatCustomRuleLine(tok, "DIRECT"))
	}
	for _, tok := range p.proxyRules {
		b.WriteString(formatCustomRuleLine(tok, "PROXY"))
	}
	b.WriteString("  - IP-CIDR,127.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,172.16.0.0/12,DIRECT,no-resolve\n")
	b.WriteString("  - IP-CIDR,192.168.0.0/16,DIRECT,no-resolve\n")
	if p.includeCNRules {
		b.WriteString("  - RULE-SET,cn_domain,DIRECT\n")
		b.WriteString("  - RULE-SET,cn_ip,DIRECT\n")
	}
	b.WriteString("  - MATCH,PROXY\n")
	return b.String(), nil
}
