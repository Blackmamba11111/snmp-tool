package desktop

import "errors"

// ErrCancelled is returned when the user dismisses the native file dialog.
var ErrCancelled = errors.New("cancelled")

// ErrUnsupported is returned when the platform has no native file dialog
// implementation; callers fall back to the browser file input.
var ErrUnsupported = errors.New("native file dialog is not available")

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
