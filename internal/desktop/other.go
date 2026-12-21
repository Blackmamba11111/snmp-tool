//go:build !darwin && !windows

package desktop

// runNative falls back to the default browser on unsupported platforms.
func runNative(o Options) (string, error) {
	return openBrowser(o.URL)
}
