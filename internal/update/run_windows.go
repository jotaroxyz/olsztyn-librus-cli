//go:build windows

package update

import (
	"context"

	"golang.org/x/sys/windows"
)

// Run checks GitHub without the cache. It returns an empty URL if no update
// is available, or the installer URL even if the browser handoff fails.
func Run(ctx context.Context, current string) (string, error) {
	return run(ctx, current, openDownload)
}

func openDownload(ctx context.Context, url string) error {
	verb := windows.StringToUTF16Ptr("open")
	target := windows.StringToUTF16Ptr(url)
	if err := ctx.Err(); err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}
