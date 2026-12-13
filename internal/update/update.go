// Package update checks GitHub for newer releases and stages explicit updates.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"librus/internal/appdata"
)

const (
	// CacheFile is the update-check cache name next to the session file.
	CacheFile = "update.json"

	repoSlug     = "jotaroxyz/olsztyn-librus-cli"
	releasesURL  = "https://github.com/" + repoSlug + "/releases"
	releasesPage = releasesURL + "/latest"
	latestURL    = "https://api.github.com/repos/" + repoSlug + "/releases/latest"
	cacheTTL     = 15 * time.Minute
)

var errInvalidRelease = errors.New("github: nieprawidłowe dane wydania")

// seams is the package's only mutable test seam. production reads the
// defaults; tests replace fields via swapSeams (seams_test.go) and
// restore them on cleanup. kept as package globals, not deps-style
// injection, because cli already injects Run/Notify through main and
// no production caller needs to override these. immutable vars
// (errInvalidRelease, releaseTagPattern) are not seams.
type seamSet struct {
	latestURL      string
	httpClient     *http.Client
	downloadClient *http.Client
	now            func() time.Time
}

var seams = seamSet{
	latestURL:      latestURL,
	httpClient:     &http.Client{Timeout: 2 * time.Second},
	downloadClient: &http.Client{Timeout: 5 * time.Minute},
	now:            time.Now,
}

type cache struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

// DefaultCachePath returns the per-user update cache, or "" when unknown.
func DefaultCachePath() string {
	if appdata.BaseDir() == "" {
		return ""
	}
	return appdata.File(CacheFile)
}

// RemoveCache deletes the cached update check.
func RemoveCache() error {
	path := DefaultCachePath()
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("nie można usunąć %s: %w", path, err)
	}
	return nil
}

// Notify writes a single line to w when a newer release than current exists.
func Notify(ctx context.Context, current string, w io.Writer, cachePath string) {
	c, ok := readCache(cachePath)
	if !ok || seams.now().Sub(c.CheckedAt) >= cacheTTL {
		if latest, err := latestVersion(ctx); err == nil {
			c.Latest = latest
		}
		c.CheckedAt = seams.now()
		writeCache(cachePath, c)
	}
	if c.Latest == "" || !IsNewer(current, c.Latest) {
		return
	}
	fmt.Fprintf(w, "Dostępna jest nowsza wersja librus-cli: %s (masz %s). Pobierz: %s\n",
		strings.TrimPrefix(c.Latest, "v"), strings.TrimPrefix(current, "v"), releasesPage)
}

func latestVersion(ctx context.Context) (string, error) {
	tag, err := fetchReleaseTag(ctx, false)
	if err == nil && tag == "" {
		return "", errors.New("github: brak tag_name")
	}
	return tag, err
}

func fetchReleaseTag(ctx context.Context, strict bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, seams.latestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "librus-cli")
	resp, err := seams.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github: %s", resp.Status)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	dec := json.NewDecoder(resp.Body)
	if err := dec.Decode(&release); err != nil {
		return "", err
	}
	if strict {
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return "", errInvalidRelease
		}
	}
	return release.TagName, nil
}

// IsNewer reports whether latest is a higher version than current. Unparseable
// versions are never newer.
func IsNewer(current, latest string) bool {
	cur, ok := parseVersion(current)
	if !ok {
		return false
	}
	lat, ok := parseVersion(latest)
	if !ok {
		return false
	}
	for i := range cur {
		if lat[i] != cur[i] {
			return lat[i] > cur[i]
		}
	}
	return false
}

// parseVersion accepts an optional leading v and ignores -pre/+build suffixes.
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

func readCache(path string) (cache, bool) {
	if path == "" {
		return cache{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cache{}, false
	}
	var c cache
	if err := json.Unmarshal(data, &c); err != nil {
		return cache{}, false
	}
	return c, true
}

func writeCache(path string, c cache) {
	if path == "" {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), appdata.DirMode); err != nil {
		return
	}
	_ = os.WriteFile(path, data, appdata.FileMode)
}
