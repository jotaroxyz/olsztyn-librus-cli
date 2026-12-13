package update

import (
	"context"
	"regexp"
)

// immutable: compiled once, never mutated; not a test seam (see seamSet).
var releaseTagPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func run(ctx context.Context, current string, open func(context.Context, string) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tag, err := fetchReleaseTag(ctx, true)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil {
		return "", err
	}
	if _, ok := parseVersion(tag); !ok || !releaseTagPattern.MatchString(tag) {
		return "", errInvalidRelease
	}
	if !IsNewer(current, tag) {
		return "", nil
	}

	url := releasesURL + "/download/" + tag + "/librus-setup.exe"
	err = open(ctx, url)
	if err == nil {
		return url, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	return url, err
}
