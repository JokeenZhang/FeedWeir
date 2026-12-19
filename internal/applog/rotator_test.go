package applog

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingFileWriterAndTail(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, DefaultLogFileName)
	rw, err := NewRotatingFileWriter(logPath, 120, 3)
	if err != nil {
		t.Fatalf("NewRotatingFileWriter failed: %v", err)
	}
	defer rw.Close()

	for i := 0; i < 12; i++ {
		line := "level=INFO msg=\"entry\" padding=01234567890123456789\n"
		if _, wErr := rw.Write([]byte(line)); wErr != nil {
			t.Fatalf("Write %d failed: %v", i, wErr)
		}
	}

	files, err := ListLogFiles(dir)
	if err != nil {
		t.Fatalf("ListLogFiles failed: %v", err)
	}
	if len(files) < 2 {
		t.Fatalf("expected rotated backup files, got %d: %+v", len(files), files)
	}
	if files[0].Name != DefaultLogFileName {
		t.Fatalf("expected newest file %s first, got %s", DefaultLogFileName, files[0].Name)
	}
	if _, err := os.Stat(filepath.Join(dir, DefaultLogFileName+".4")); !os.IsNotExist(err) {
		t.Fatalf("expected maxBackups=3 cap, found .4 file")
	}

	lines, err := ReadTailFromDir(dir, 5, 1024*1024)
	if err != nil {
		t.Fatalf("ReadTailFromDir failed: %v", err)
	}
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines from tail, got %d", len(lines))
	}
	for _, l := range lines {
		if !strings.Contains(l, "msg=\"entry\"") {
			t.Fatalf("unexpected log line: %q", l)
		}
	}
}

func TestInitWithFileAndDynamicLevel(t *testing.T) {
	dir := t.TempDir()
	var stderrBuf bytes.Buffer
	logger, closer, err := InitWithFile("info", "text", &stderrBuf, dir, 1, 2)
	if err != nil {
		t.Fatalf("InitWithFile failed: %v", err)
	}
	t.Cleanup(func() {
		if closer != nil {
			_ = closer.Close()
		}
		Init("info", "text", os.Stderr)
	})

	if !FileLoggingEnabled() {
		t.Fatalf("expected FileLoggingEnabled() to be true")
	}
	logger.Debug("hidden-debug-msg")
	if strings.Contains(stderrBuf.String(), "hidden-debug-msg") {
		t.Fatalf("debug message should be suppressed at info level")
	}
	lvl, ok := SetLevel("debug")
	if !ok || lvl != "debug" {
		t.Fatalf("SetLevel(debug) failed: %q %v", lvl, ok)
	}
	logger.Debug("visible-debug-msg", "token", "super-secret")
	if !strings.Contains(stderrBuf.String(), "visible-debug-msg") {
		t.Fatalf("debug message should appear after dynamic SetLevel(debug)")
	}
	if strings.Contains(stderrBuf.String(), "super-secret") {
		t.Fatalf("secret token leaked in log output")
	}

	tail, err := ReadTail(20, 64*1024)
	if err != nil {
		t.Fatalf("ReadTail failed: %v", err)
	}
	joined := strings.Join(tail, "\n")
	if !strings.Contains(joined, "visible-debug-msg") {
		t.Fatalf("expected visible-debug-msg in rolling log file, got: %s", joined)
	}
}
