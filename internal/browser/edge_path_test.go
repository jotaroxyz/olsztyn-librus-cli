package browser

// edgePath is a test-only alias for browserPath; production code calls
// browserPath directly.
func edgePath() (string, error) {
	return browserPath()
}
