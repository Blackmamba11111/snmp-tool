//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Cocoa
#import <Cocoa/Cocoa.h>

// Some multi-display layouts make the default window placement land on an
// off-screen coordinate. Force the window into the main screen's visible frame
// and bring the app to the front.
static void snmptool_present(int wantW, int wantH) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
		[NSApp activateIgnoringOtherApps:YES];
		NSScreen *screen = [NSScreen mainScreen];
		NSRect vf = [screen visibleFrame];
		for (NSWindow *w in [NSApp windows]) {
			if ([w level] != NSNormalWindowLevel) {
				continue;
			}
			NSRect f = [w frame];
			if (f.size.width < 200 || f.size.height < 200) {
				continue;
			}
			if (wantW > 0 && wantH > 0) {
				f.size.width = wantW;
				f.size.height = wantH;
			}
			if (f.size.width > vf.size.width) {
				f.size.width = vf.size.width;
			}
			if (f.size.height > vf.size.height) {
				f.size.height = vf.size.height;
			}
			f.origin.x = vf.origin.x + (vf.size.width - f.size.width) / 2.0;
			f.origin.y = vf.origin.y + (vf.size.height - f.size.height) / 2.0;
			[w setFrame:f display:YES];
			[w makeKeyAndOrderFront:nil];
		}
	});
}
*/
import "C"

import (
	"runtime"

	webview "github.com/webview/webview_go"
)

// runNative hosts the UI in a WKWebView backed window.
func runNative(o Options) (string, error) {
	if o.ForceBrowser {
		return openBrowser(o.URL)
	}
	// Cocoa requires UI work on the main thread.
	runtime.LockOSThread()

	w := webview.New(false)
	if w == nil {
		Logf("webview unavailable, falling back to browser")
		return openBrowser(o.URL)
	}
	defer w.Destroy()
	w.SetTitle(o.Title)
	w.SetSize(o.Width, o.Height, webview.HintNone)
	w.Navigate(o.URL)
	// Runs once the Cocoa run loop is up, so the window exists by then.
	C.snmptool_present(C.int(o.Width), C.int(o.Height))
	w.Run()
	return "window", nil
}
