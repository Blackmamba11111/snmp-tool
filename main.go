package main

import (
	"embed"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"snmptool/internal/api"
	"snmptool/internal/desktop"
	"snmptool/internal/mib"
	"snmptool/internal/snmpcli"
)

//go:embed all:web
var webRoot embed.FS

const appVersion = "1.0.2"

func main() {
	var (
		portFlag    int
		browserOnly bool
		headless    bool
		route       string
		showVersion bool
	)
	flag.IntVar(&portFlag, "port", 0, "本地 HTTP 端口（0 表示自动选择空闲端口）")
	flag.BoolVar(&browserOnly, "browser", false, "使用系统浏览器打开，而不是内置窗口")
	flag.BoolVar(&headless, "headless", false, "仅启动本地服务，不打开窗口")
	flag.StringVar(&route, "route", "", "启动时附加到 URL 的查询串，例如 tab=recv")
	flag.BoolVar(&showVersion, "version", false, "打印版本号后退出")
	flag.Parse()

	if showVersion {
		fmt.Printf("SNMP Tool %s\n", appVersion)
		return
	}

	// GUI builds have no console; route diagnostics to a temp log file.
	logFile, err := os.OpenFile(desktopLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.SetOutput(io.Discard)
	} else {
		defer logFile.Close()
		log.SetOutput(logFile)
	}

	store := mib.NewStore()
	store.LoadBuiltin()
	nodes, modules := store.Stats()
	desktop.Logf("startup: %d modules, %d nodes", modules, nodes)

	receiver := snmpcli.NewTrapReceiver(store)

	// One shutdown path for the UI button, the liveness watchdog and normal
	// window close: stop listeners, remove this instance's per-process files
	// (e.g. its WebView2 data folder) and leave without lingering.
	live := api.NewLiveness(120*time.Second, 35*time.Second, time.Now())
	var quitOnce sync.Once
	shutdown := func(reason string) {
		quitOnce.Do(func() {
			desktop.Logf("shutdown: %s", reason)
			receiver.Stop()
			desktop.Cleanup()
			time.Sleep(120 * time.Millisecond)
			os.Exit(0)
		})
	}

	static, err := fs.Sub(webRoot, "web")
	if err != nil {
		desktop.Logf("embedded web assets missing: %v", err)
		return
	}

	srv := &api.Server{
		Store:     store,
		Recv:      receiver,
		Static:    static,
		Version:   appVersion,
		StatePath: statePath(),
		Liveness:  live,
		OnQuit: func() {
			shutdown("ui quit")
		},
	}

	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", portFlag))
	if err != nil {
		desktop.Logf("cannot bind local port: %v", err)
		fmt.Fprintf(os.Stderr, "无法绑定本地端口：%v\n", err)
		return
	}
	addr := listener.Addr().(*net.TCPAddr)
	url := fmt.Sprintf("http://127.0.0.1:%d/", addr.Port)
	desktop.Logf("listening on %s", url)

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := httpSrv.Serve(listener); err != nil && err != http.ErrServerClosed {
			desktop.Logf("http server stopped: %v", err)
		}
	}()

	if headless {
		fmt.Printf("SNMP Tool %s listening on %s\n", appVersion, url)
		select {}
	}

	// A page heartbeat owns process lifetime: when the window or fallback
	// browser tab is gone, or never finishes loading, the process exits
	// instead of staying around without a window.
	go watchLiveness(live, shutdown)

	openURL := url
	if route != "" {
		openURL += "?" + strings.TrimPrefix(route, "?")
	}
	desktop.Logf("opening %s", openURL)
	mode, err := desktop.Run(desktop.Options{
		URL:          openURL,
		Title:        "SNMP Tool",
		Width:        1280,
		Height:       840,
		ForceBrowser: browserOnly,
	})
	if err != nil {
		desktop.Logf("window error: %v", err)
	}
	desktop.Logf("exit (mode=%s)", mode)
	receiver.Stop()
}

func desktopLogPath() string {
	return desktop.LogFilePath()
}

// watchLiveness polls the UI heartbeat and triggers shutdown when the page is
// gone. The SNMP engine and local HTTP server live in this GUI process, so a
// windowless process must not linger in the background.
func watchLiveness(live *api.Liveness, shutdown func(reason string)) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for now := range ticker.C {
		if stop, reason := live.Tick(now); stop {
			shutdown(reason)
			return
		}
	}
}

// statePath resolves where the last UI session is stored. SNMPTOOL_STATE
// overrides the location ("-" disables persistence) so tests and portable
// setups can redirect it without touching the real user profile.
func statePath() string {
	if v, ok := os.LookupEnv("SNMPTOOL_STATE"); ok {
		if v == "" || v == "-" {
			return ""
		}
		return v
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "SNMPTool", "state.json")
}
