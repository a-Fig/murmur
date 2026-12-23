//go:build darwin || (linux && desktop)

package desktop

import "github.com/crgimenes/glaze"

// newWebView makes the window. It has its web view for as long as it is open, except on Windows.
func newWebView(opts glaze.Options, _ [3]byte) (glaze.WebView, error) {
	defer beforeWindow()()
	return glaze.NewWithOptions(opts)
}
