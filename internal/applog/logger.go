package applog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	levelVar      = new(slog.LevelVar)
	stateMu       sync.RWMutex
	activeLevel   = "info"
	activeFormat  = "text"
	activeLogsDir string
	activeFile    *RotatingFileWriter
)

var sensitiveStringKeys = map[string]struct{}{
	"password":       {},
	"passwd":         {},
	"pwd":            {},
	"secret":         {},
	"token":          {},
	"access_token":   {},
	"refresh_token":  {},
	"renderer_token":    {},
	"embedding_api_key": {},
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

// NormalizeLevel normalizes a level string to "debug", "info", "warn", or "error".
func NormalizeLevel(raw string) (string, slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return "debug", slog.LevelDebug, true
	case "", "info":
		return "info", slog.LevelInfo, true
	case "warn", "warning":
		return "warn", slog.LevelWarn, true
	case "error":
		return "error", slog.LevelError, true
	default:
		return "info", slog.LevelInfo, false
	}
}

// Init configures the global default slog logger with redaction rules and returns it.
// Calling Init resets any previously attached rolling file logger state (keeping tests isolated).
func Init(levelStr, formatStr string, out io.Writer) *slog.Logger {
	logger := initWithWriter(levelStr, formatStr, out)
	stateMu.Lock()
	activeLogsDir = ""
	activeFile = nil
	stateMu.Unlock()
	return logger
}

// InitWithFile configures the global default slog logger to write to both out (default os.Stderr)
// and a size-rotated file at <logsDir>/feedweir.log. If logsDir is empty or maxSizeMB <= 0,
// it behaves identically to Init. On file creation error, stderr-only logging is installed and the error is returned.
func InitWithFile(levelStr, formatStr string, out io.Writer, logsDir string, maxSizeMB, maxFiles int) (*slog.Logger, io.Closer, error) {
	if out == nil {
		out = os.Stderr
	}
	trimmedDir := strings.TrimSpace(logsDir)
	if trimmedDir == "" || maxSizeMB <= 0 {
		return Init(levelStr, formatStr, out), nil, nil
	}
	if maxFiles < 1 {
		maxFiles = 5
	}
	rf, err := NewRotatingFileWriter(filepath.Join(trimmedDir, DefaultLogFileName), int64(maxSizeMB)*1024*1024, maxFiles)
	if err != nil {
		return Init(levelStr, formatStr, out), nil, err
	}
	logger := initWithWriter(levelStr, formatStr, io.MultiWriter(out, rf))
	stateMu.Lock()
	activeLogsDir = trimmedDir
	activeFile = rf
	stateMu.Unlock()
	return logger, rf, nil
}

func initWithWriter(levelStr, formatStr string, out io.Writer) *slog.Logger {
	if out == nil {
		out = os.Stderr
	}
	normLevel, lvl, _ := NormalizeLevel(levelStr)
	normFormat := NormalizeFormat(formatStr)
	levelVar.Set(lvl)
	stateMu.Lock()
	activeLevel = normLevel
	activeFormat = normFormat
	stateMu.Unlock()

	opts := &slog.HandlerOptions{
		Level: levelVar,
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
	if normFormat == "json" {
		handler = slog.NewJSONHandler(out, opts)
	} else {
		handler = slog.NewTextHandler(out, opts)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger
}

// SetLevel dynamically updates the global logger level without restarting the process.
func SetLevel(levelStr string) (string, bool) {
	normLevel, lvl, ok := NormalizeLevel(levelStr)
	if !ok {
		return CurrentLevel(), false
	}
	levelVar.Set(lvl)
	stateMu.Lock()
	activeLevel = normLevel
	stateMu.Unlock()
	return normLevel, true
}

// CurrentLevel returns the currently active normalized log level.
func CurrentLevel() string {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return activeLevel
}

// CurrentFormat returns the currently active normalized log format.
func CurrentFormat() string {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return activeFormat
}

// LogsDir returns the active file log directory, or empty when file logging is disabled.
func LogsDir() string {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return activeLogsDir
}

// FileLoggingEnabled reports whether rolling file logging is currently active.
func FileLoggingEnabled() bool {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return activeFile != nil && activeLogsDir != ""
}

// ListFiles returns active and rotated server log files when file logging is enabled.
func ListFiles() ([]LogFileInfo, error) {
	dir := LogsDir()
	if dir == "" {
		return nil, nil
	}
	return ListLogFiles(dir)
}

// ReadTail reads up to maxLines most recent lines from the active rolling log directory.
func ReadTail(maxLines, maxBytes int) ([]string, error) {
	dir := LogsDir()
	if dir == "" {
		return []string{}, nil
	}
	return ReadTailFromDir(dir, maxLines, maxBytes)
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
