package browser

// edgePath is a test-only alias for the browser discovery used by login.
func edgePath() (string, error) {
	return browserPathWithDefault(defaultBrowserPath())
}
