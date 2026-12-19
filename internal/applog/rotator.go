package applog

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultLogFileName is the active rolling server log filename under LogsDir.
	DefaultLogFileName = "feedweir.log"
	defaultMaxTailSize = 2 * 1024 * 1024
	maxAllowedTailSize = 4 * 1024 * 1024
)

// LogFileInfo describes a server log file stored on disk.
type LogFileInfo struct {
	Name       string `json:"name"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedAt string `json:"modified_at"`
}

// RotatingFileWriter writes log bytes to a single active file and rotates backups by size.
type RotatingFileWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	curSize    int64
	closed     bool
}

// NewRotatingFileWriter creates or appends to filePath, rotating when exceeding maxBytes.
func NewRotatingFileWriter(filePath string, maxBytes int64, maxBackups int) (*RotatingFileWriter, error) {
	if strings.TrimSpace(filePath) == "" {
		return nil, fmt.Errorf("empty log file path")
	}
	if maxBackups < 1 {
		maxBackups = 1
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
		return nil, err
	}
	w := &RotatingFileWriter{
		path:       filePath,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
	}
	if err := w.openActive(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *RotatingFileWriter) openActive() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file = f
	w.curSize = info.Size()
	return nil
}

func (w *RotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	// Shift feedweir.log.(N-1) -> feedweir.log.N from oldest to newest.
	for i := w.maxBackups - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", w.path, i)
		dst := fmt.Sprintf("%s.%d", w.path, i+1)
		if _, err := os.Stat(src); err == nil {
			_ = os.Remove(dst)
			if rErr := os.Rename(src, dst); rErr != nil {
				return rErr
			}
		}
	}
	// Move active feedweir.log -> feedweir.log.1 (if maxBackups == 1, overwrite .1).
	firstBackup := fmt.Sprintf("%s.1", w.path)
	if _, err := os.Stat(w.path); err == nil {
		_ = os.Remove(firstBackup)
		if rErr := os.Rename(w.path, firstBackup); rErr != nil {
			return rErr
		}
	}
	return w.openActive()
}

// Write appends p to the active log file, rotating beforehand if needed.
func (w *RotatingFileWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.file == nil {
		if err := w.openActive(); err != nil {
			return 0, err
		}
	}
	if w.maxBytes > 0 && w.curSize > 0 && w.curSize+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			// Best effort: reopen active file so subsequent logs aren't lost silently.
			if w.file == nil {
				_ = w.openActive()
			}
			if w.file == nil {
				return 0, err
			}
		}
	}
	n, err := w.file.Write(p)
	w.curSize += int64(n)
	return n, err
}

// Close closes the underlying active log file.
func (w *RotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

// ListLogFiles lists active and rotated FeedWeir log files inside logsDir ordered newest first.
func ListLogFiles(logsDir string) ([]LogFileInfo, error) {
	dir := strings.TrimSpace(logsDir)
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	type ranked struct {
		rank int
		info LogFileInfo
	}
	var found []ranked
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		rank := logFileRank(name)
		if rank < 0 {
			continue
		}
		st, statErr := ent.Info()
		if statErr != nil {
			continue
		}
		found = append(found, ranked{
			rank: rank,
			info: LogFileInfo{
				Name:       name,
				SizeBytes:  st.Size(),
				ModifiedAt: st.ModTime().UTC().Format(time.RFC3339),
			},
		})
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].rank < found[j].rank
	})
	out := make([]LogFileInfo, len(found))
	for i, item := range found {
		out[i] = item.info
	}
	return out, nil
}

func logFileRank(name string) int {
	if name == DefaultLogFileName {
		return 0
	}
	prefix := DefaultLogFileName + "."
	if strings.HasPrefix(name, prefix) {
		suffix := strings.TrimPrefix(name, prefix)
		if n, err := strconv.Atoi(suffix); err == nil && n >= 1 {
			return n
		}
	}
	return -1
}

// ReadTailFromDir returns up to maxLines most recent non-empty log lines across newest log files,
// bounded by maxBytes to avoid excessive memory usage.
func ReadTailFromDir(logsDir string, maxLines int, maxBytes int) ([]string, error) {
	if maxLines <= 0 {
		maxLines = 300
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxTailSize
	}
	if maxBytes > maxAllowedTailSize {
		maxBytes = maxAllowedTailSize
	}
	files, err := ListLogFiles(logsDir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return []string{}, nil
	}

	remainingBytes := maxBytes
	var chunks [][]byte
	collectedLines := 0

	// files is newest first (feedweir.log, feedweir.log.1, ...).
	for _, fInfo := range files {
		if remainingBytes <= 0 || collectedLines >= maxLines {
			break
		}
		fullPath := filepath.Join(logsDir, fInfo.Name)
		data, truncated, readErr := readFileTail(fullPath, remainingBytes)
		if readErr != nil || len(data) == 0 {
			continue
		}
		if truncated {
			// Drop the potentially split first line when we jumped into the middle of a file.
			if idx := bytes.IndexByte(data, '\n'); idx >= 0 && idx+1 < len(data) {
				data = data[idx+1:]
			}
		}
		remainingBytes -= len(data)
		chunks = append(chunks, data)
		collectedLines += bytes.Count(bytes.TrimRight(data, "\r\n"), []byte{'\n'}) + 1
	}

	if len(chunks) == 0 {
		return []string{}, nil
	}

	// Reverse chunks so content is ordered oldest -> newest.
	var lines []string
	for i := len(chunks) - 1; i >= 0; i-- {
		scanner := bufio.NewScanner(bytes.NewReader(chunks[i]))
		scanner.Buffer(make([]byte, 0, 16*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if line != "" {
				lines = append(lines, line)
			}
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

func readFileTail(path string, maxBytes int) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	size := st.Size()
	if size <= 0 {
		return nil, false, nil
	}
	truncated := false
	offset := int64(0)
	if size > int64(maxBytes) {
		offset = size - int64(maxBytes)
		truncated = true
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, false, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)))
	if err != nil {
		return nil, false, err
	}
	return data, truncated, nil
}
