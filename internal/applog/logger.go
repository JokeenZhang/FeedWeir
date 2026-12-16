package applog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var sensitiveStringKeys = map[string]struct{}{
	"password":       {},
	"passwd":         {},
	"pwd":            {},
	"secret":         {},
	"token":          {},
	"access_token":   {},
	"refresh_token":  {},
	"renderer_token": {},
	"cookie":         {},
	"request_cookie": {},
	"authorization":  {},
	"api_key":        {},
	"apikey":         {},
	"sig":            {},
	"signature":      {},
	"username":       {},
	"raw_query":      {},
	"rawquery":       {},
	"query":          {},
}

var redactableStringKeys = map[string]struct{}{
	slog.MessageKey: {},
	"error":         {},
	"err":           {},
	"direct_error":  {},
	"reason":        {},
	"panic":         {},
}

// ParseLevel converts a configured level string into slog.Level.
func ParseLevel(raw string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, true
	case "", "info":
		return slog.LevelInfo, true
	case "warn", "warning":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	default:
		return slog.LevelInfo, false
	}
}

// NormalizeFormat normalizes the log output format to "text" or "json".
func NormalizeFormat(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "json") {
		return "json"
	}
	return "text"
}

// Init configures the global default slog logger with redaction rules and returns it.
func Init(levelStr, formatStr string, out io.Writer) *slog.Logger {
	if out == nil {
		out = os.Stderr
	}
	lvl, _ := ParseLevel(levelStr)
	opts := &slog.HandlerOptions{
		Level: lvl,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			k := strings.ToLower(a.Key)
			if _, ok := sensitiveStringKeys[k]; ok {
				return slog.String(a.Key, "[REDACTED]")
			}
			if a.Value.Kind() == slog.KindAny {
				if errVal, ok := a.Value.Any().(error); ok && errVal != nil {
					return slog.String(a.Key, RedactError(errVal))
				}
				return a
			}
			if a.Value.Kind() != slog.KindString {
				return a
			}
			if k == "stack" {
				return slog.String(a.Key, RedactStack(a.Value.String()))
			}
			if _, ok := redactableStringKeys[k]; ok {
				return slog.String(a.Key, RedactString(a.Value.String()))
			}
			return a
		},
	}

	var handler slog.Handler
	if NormalizeFormat(formatStr) == "json" {
		handler = slog.NewJSONHandler(out, opts)
	} else {
		handler = slog.NewTextHandler(out, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger
}

// L returns the default logger tagged with the given component name.
func L(component string) *slog.Logger {
	if component == "" {
		return slog.Default()
	}
	return slog.Default().With("component", component)
}

// StdErrorLogger adapts the structured component logger to *log.Logger for net/http.Server.ErrorLog.
func StdErrorLogger(component string) *log.Logger {
	return slog.NewLogLogger(L(component).Handler(), slog.LevelError)
}

type requestMetaKey struct{}

// RequestMeta holds per-request correlation and authenticated identity metadata.
type RequestMeta struct {
	mu         sync.Mutex
	reqID      string
	userID     int64
	authMethod string
}

// WithRequestMeta attaches a new RequestMeta with an 8-char request ID to ctx.
func WithRequestMeta(ctx context.Context) (context.Context, *RequestMeta) {
	meta := &RequestMeta{reqID: newRequestID()}
	return context.WithValue(ctx, requestMetaKey{}, meta), meta
}

// SetRequestUser records the authenticated user ID and auth method on the request context.
func SetRequestUser(ctx context.Context, userID int64, authMethod string) {
	if ctx == nil {
		return
	}
	meta, ok := ctx.Value(requestMetaKey{}).(*RequestMeta)
	if !ok || meta == nil {
		return
	}
	meta.mu.Lock()
	meta.userID = userID
	meta.authMethod = authMethod
	meta.mu.Unlock()
}

// RequestID extracts the current request ID from ctx, if present.
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	meta, ok := ctx.Value(requestMetaKey{}).(*RequestMeta)
	if !ok || meta == nil {
		return ""
	}
	meta.mu.Lock()
	id := meta.reqID
	meta.mu.Unlock()
	return id
}

// Snapshot returns a race-safe copy of the request metadata.
func (m *RequestMeta) Snapshot() (reqID string, userID int64, authMethod string) {
	if m == nil {
		return "", 0, ""
	}
	m.mu.Lock()
	reqID = m.reqID
	userID = m.userID
	authMethod = m.authMethod
	m.mu.Unlock()
	return reqID, userID, authMethod
}

func newRequestID() string {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 16)
}
