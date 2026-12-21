//go:build !(darwin && cgo)

package desktop

// PickFiles is unavailable on this platform; callers fall back to the browser
// file input (WebView2 and browsers implement it natively).
func PickFiles(title string, multiple bool) ([]string, error) {
	return nil, ErrUnsupported
}
