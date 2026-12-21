package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

var (
	cleanupMu   sync.Mutex
	cleanupFns  []func()
	cleanupDone bool
)

// registerCleanup adds a per-instance cleanup (e.g. the WebView2 data folder
// created for this process). It runs at most once via Cleanup.
func registerCleanup(fn func()) {
	cleanupMu.Lock()
	cleanupFns = append(cleanupFns, fn)
	cleanupMu.Unlock()
}

// Cleanup runs the registered per-instance cleanups exactly once. It is safe
// to call from the normal window-close path and from an emergency exit path
// (UI "quit" button, liveness watchdog) that ends with os.Exit.
func Cleanup() {
	cleanupMu.Lock()
	if cleanupDone {
		cleanupMu.Unlock()
		return
	}
	cleanupDone = true
	fns := cleanupFns
	cleanupFns = nil
	cleanupMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// Options configures the application window.
type Options struct {
	URL          string
	Title        string
	Width        int
	Height       int
	ForceBrowser bool
}

// Run shows the UI and blocks until the process should exit.
// The returned string reports the mode that was used.
func Run(o Options) (string, error) {
	if o.Width <= 0 {
		o.Width = 1280
	}
	if o.Height <= 0 {
		o.Height = 840
	}
	if o.Title == "" {
		o.Title = "SNMP Tool"
	}
	return runNative(o)
}

// openBrowser launches the system default browser and blocks so the local
// server keeps serving the page.
func openBrowser(url string) (string, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return "browser", fmt.Errorf("cannot open browser: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	waitForever()
	return "browser", nil
}

// waitForever keeps the process (and therefore the HTTP server) alive.
func waitForever() {
	for {
		time.Sleep(time.Hour)
	}
}

func LogFilePath() string {
	return fmt.Sprintf("%s%csnmptool.log", os.TempDir(), os.PathSeparator)
}

// Logf appends a diagnostic line to the temp log file.
func Logf(format string, args ...any) {
	f, err := os.OpenFile(LogFilePath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}
