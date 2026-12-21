package browser

func edgePath() (string, error) {
	return browserPathWithDefault(defaultBrowserPath())
}
