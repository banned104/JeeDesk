// Package applog redirects the standard logger into a file next to config.json so a GUI build,
// which has no console, still leaves a trace, and keeps a crash marker between runs.
package applog

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

const (
	// MaxSize is the size at which app.log is rotated to app.log.1.
	MaxSize = 2 << 20
	logDir  = "logs"
	logName = "app.log"
	marker  = ".running"
)

// Setup opens <baseDir>/logs/app.log (rotating it first when it grew past MaxSize) and sends the
// standard logger to both the file and stderr, so `wails dev` keeps its console output. The
// returned function closes the file.
func Setup(baseDir string) (string, func(), error) {
	dir := filepath.Join(baseDir, logDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, err
	}
	path := filepath.Join(dir, logName)

	if info, err := os.Stat(path); err == nil && info.Size() > MaxSize {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return "", nil, err
	}

	// The file goes first and stderr is wrapped: a GUI build has no valid stderr handle, and
	// io.MultiWriter stops at the first error, which used to swallow every line.
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(io.MultiWriter(file, bestEffortWriter{inner: os.Stderr}))

	// A GUI build has no usable stderr, and the standard logger is not the only thing writing
	// there: the runtime prints panics straight to fd 2, bypassing the log package. A panic on a
	// goroutine without its own recover therefore vanished without a trace (no stack anywhere,
	// the process just died) — seen 2026-11-29. The runtime re-reads the handle on every write
	// (runtime.write1 calls GetStdHandle each time, no caching), so pointing the process
	// STDERR slot at the log file makes every panic traceback land in app.log. os.Stderr itself
	// is left alone: it already goes through bestEffortWriter in the MultiWriter, and replacing
	// it would double every line.
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd()))

	return path, func() { _ = file.Close() }, nil
}

// bestEffortWriter keeps a broken console from silencing the log file.
type bestEffortWriter struct {
	inner io.Writer
}

func (w bestEffortWriter) Write(p []byte) (int, error) {
	_, _ = w.inner.Write(p)
	return len(p), nil
}

// LogPath returns where Setup would put the log file for baseDir.
func LogPath(baseDir string) string {
	return filepath.Join(baseDir, logDir, logName)
}

// LatestReportPath returns the file that names the newest crash report, so the next start can point
// the user at it. The file is called last-panic.txt for compatibility with older builds.
func LatestReportPath(baseDir string) string {
	return filepath.Join(baseDir, logDir, "last-panic.txt")
}

// MarkerPath returns the file whose presence means the previous run never finished.
func MarkerPath(baseDir string) string {
	return filepath.Join(baseDir, logDir, marker)
}

// PreviousRunCrashed reports whether the marker from an earlier run is still on disk.
func PreviousRunCrashed(baseDir string) bool {
	_, err := os.Stat(MarkerPath(baseDir))
	return err == nil
}

// WriteMarker records that a run has started.
func WriteMarker(baseDir string) error {
	path := MarkerPath(baseDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(time.Now().Format(time.RFC3339)), 0o644)
}

// ClearMarker removes the crash marker after a clean shutdown.
func ClearMarker(baseDir string) {
	_ = os.Remove(MarkerPath(baseDir))
}

// RecordPanic records a startup failure: wails.Run returned an error, or the app could not come up.
// It is not a recovered panic, but it uses the same report shape so the next start finds one format.
func RecordPanic(baseDir string, value any) {
	writeCrashFile(baseDir, "startup", value, nil, "")
}
