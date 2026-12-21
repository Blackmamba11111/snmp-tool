//go:build darwin && cgo

package desktop

/*
#include <stdlib.h>

void snmptool_pick_async(const char *title, int multiple);
*/
import "C"

import (
	"strings"
	"sync"
	"time"
	"unsafe"
)

var (
	pickMu   sync.Mutex
	pickCh   chan []string
	pickBusy sync.Mutex
)

// snmptoolPickDone is called from Objective-C once the panel closes.
// paths is a malloc'd, newline-separated list (NULL on cancel).
//
//export snmptoolPickDone
func snmptoolPickDone(paths *C.char, ok C.int) {
	pickMu.Lock()
	ch := pickCh
	pickMu.Unlock()
	if ch == nil {
		return
	}
	if ok == 0 || paths == nil {
		ch <- nil
		return
	}
	defer C.free(unsafe.Pointer(paths))
	var out []string
	for _, p := range strings.Split(C.GoString(paths), "\n") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	ch <- out
}

// PickFiles opens a native NSOpenPanel and returns the chosen absolute paths.
// It must not be called from inside a WebKit callback: the WKWebView file input
// path is unreliable, so the dialog is driven from our own HTTP handler.
func PickFiles(title string, multiple bool) ([]string, error) {
	// Only one panel may be open at a time.
	if !pickBusy.TryLock() {
		return nil, ErrCancelled
	}
	defer pickBusy.Unlock()

	ch := make(chan []string, 1)
	pickMu.Lock()
	pickCh = ch
	pickMu.Unlock()
	defer func() {
		pickMu.Lock()
		pickCh = nil
		pickMu.Unlock()
	}()

	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	C.snmptool_pick_async(cTitle, C.int(btoi(multiple)))

	select {
	case paths := <-ch:
		if paths == nil {
			return nil, ErrCancelled
		}
		return paths, nil
	case <-time.After(10 * time.Minute):
		return nil, ErrCancelled
	}
}
