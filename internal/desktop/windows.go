//go:build windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
)

// runNative hosts the UI in a WebView2 window. Several instances may run at
// the same time: each gets its own WebView2 user data folder, because
// concurrent instances sharing one folder make WebView2 environment creation
// fail. When the runtime is missing or window creation fails, the UI opens in
// an Edge/Chrome app window instead; the page heartbeat in main then decides
// when the process exits.
func runNative(o Options) (string, error) {
	runtime.LockOSThread()

	if !o.ForceBrowser {
		dataDir, dirErr := prepareInstanceDataDir()
		if dirErr != nil {
			// Without a private data folder a native window could collide with
			// other instances, so fall back to the external app window.
			Logf("instance data dir unavailable: %v, skipping native window", dirErr)
		} else {
			registerCleanup(func() { removeInstanceDataDir(dataDir) })
			version, verErr := webviewloader.GetInstalledVersion()
			if verErr != nil || version == "" {
				Logf("webview2 runtime not available (version=%q err=%v), skipping native window", version, verErr)
			} else {
				Logf("webview2 runtime %s, instance data dir %s", version, dataDir)
				w := webview2.NewWithOptions(webview2.WebViewOptions{
					Debug:     false,
					AutoFocus: true,
					DataPath:  dataDir,
					WindowOptions: webview2.WindowOptions{
						Title:  o.Title,
						Width:  uint(o.Width),
						Height: uint(o.Height),
						Center: true,
					},
				})
				if w != nil {
					w.Navigate(o.URL)
					w.Run()
					w.Destroy()
					Cleanup()
					return "window", nil
				}
				// The library creates its native window before WebView2
				// initialization and does not destroy it when initialization
				// fails. Close it so the fallback does not leave a blank window
				// (and a windowless process) behind.
				if n := destroyOwnWebviewWindows(); n > 0 {
					Logf("window creation failed: destroyed %d orphan window(s)", n)
				}
				Logf("window creation failed, trying app window fallback")
			}
		}
		if launchAppWindow(o.URL, o.Width, o.Height) {
			Logf("fallback: external app window launched")
			waitForever()
			return "app-window", nil
		}
		Logf("fallback: no Edge/Chrome executable found, using default browser")
	}
	return openBrowser(o.URL)
}

func launchAppWindow(url string, width, height int) bool {
	var candidates []string
	add := func(base, rel string) {
		if base == "" {
			return
		}
		p := filepath.Join(base, rel)
		if _, err := os.Stat(p); err == nil {
			candidates = append(candidates, p)
		}
	}
	progFiles := os.Getenv("ProgramFiles")
	progFilesX86 := os.Getenv("ProgramFiles(x86)")
	localApp := os.Getenv("LOCALAPPDATA")
	add(progFilesX86, `Microsoft\Edge\Application\msedge.exe`)
	add(progFiles, `Microsoft\Edge\Application\msedge.exe`)
	add(localApp, `Microsoft\Edge\Application\msedge.exe`)
	add(progFiles, `Google\Chrome\Application\chrome.exe`)
	add(progFilesX86, `Google\Chrome\Application\chrome.exe`)
	add(localApp, `Google\Chrome\Application\chrome.exe`)

	args := []string{
		"--app=" + url,
		fmt.Sprintf("--window-size=%d,%d", width, height),
		"--no-first-run",
		"--no-default-browser-check",
	}
	for _, exe := range candidates {
		cmd := exec.Command(exe, args...)
		if err := cmd.Start(); err == nil {
			go func() { _ = cmd.Wait() }()
			return true
		}
	}
	return false
}

// destroyOwnWebviewWindows destroys top-level windows of the go-webview2
// window class ("webview") that belong to this process only, so a concurrent
// instance's window is never touched.
func destroyOwnWebviewWindows() int {
	pid := uint32(os.Getpid())
	var targets []uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var wpid uint32
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if wpid != pid {
			return 1
		}
		var buf [64]uint16
		n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n > 0 && windows.UTF16ToString(buf[:n]) == "webview" {
			targets = append(targets, hwnd)
		}
		return 1
	})
	procEnumWindows.Call(cb, 0)
	for _, h := range targets {
		procDestroyWindow.Call(h)
	}
	return len(targets)
}

// instanceDataRoot is the parent of the per-instance WebView2 data folders.
// Each process uses its own child folder: WebView2 cannot initialize two
// environments concurrently against the same user data folder.
func instanceDataRoot() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "SNMPTool", "webview2")
}

// prepareInstanceDataDir creates this instance's WebView2 user data folder and
// sweeps folders left behind by crashed instances. Keeping the folder per
// process is what allows several instances to run side by side.
func prepareInstanceDataDir() (string, error) {
	root := instanceDataRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	sweepStaleInstanceDirs(root, 7*24*time.Hour)
	dir := filepath.Join(root, fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.WriteFile(filepath.Join(dir, "owner.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	return dir, nil
}

// sweepStaleInstanceDirs removes data folders older than maxAge whose recorded
// owner process is no longer alive. Folders of running instances are kept even
// when old.
func sweepStaleInstanceDirs(root string, maxAge time.Duration) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		full := filepath.Join(root, e.Name())
		if pid := ownerPID(full); pid > 0 && processAlive(pid) {
			continue
		}
		_ = os.RemoveAll(full)
	}
}

func ownerPID(dir string) int {
	raw, err := os.ReadFile(filepath.Join(dir, "owner.pid"))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0
	}
	return pid
}

// processAlive reports whether pid belongs to a running process. Access denied
// means the process exists under another user or integrity level.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == 259 // STILL_ACTIVE
}

// removeInstanceDataDir deletes this instance's WebView2 folder. The browser
// helper processes release their files a moment after the host lets go, so
// removal is retried briefly; anything still locked is swept on a later start.
func removeInstanceDataDir(dir string) {
	if dir == "" {
		return
	}
	for i := 0; i < 8; i++ {
		if err := os.RemoveAll(dir); err == nil {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	Logf("instance data dir still in use, left for the next sweep: %s", dir)
}
