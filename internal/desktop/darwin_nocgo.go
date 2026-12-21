//go:build darwin && !cgo

package desktop

// runNative falls back to the browser when CGO is unavailable.
func runNative(o Options) (string, error) {
	return openBrowser(o.URL)
}
