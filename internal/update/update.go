package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"librus/internal/appdata"
)

const (
	CacheFile = "update.json"

	repoSlug     = "jotaroxyz/olsztyn-librus-cli"
	releasesURL  = "https://github.com/" + repoSlug + "/releases"
	releasesPage = releasesURL + "/latest"
	latestURL    = "https://api.github.com/repos/" + repoSlug + "/releases/latest"
	cacheTTL     = 15 * time.Minute
)

const maxInstallerSize = 128 << 20

type cache struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

var errInvalidRelease = errors.New("github: nieprawidłowe dane wydania")

var releaseTagPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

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

func DefaultCachePath() string {
	if appdata.BaseDir() == "" {
		return ""
	}
	return appdata.File(CacheFile)
}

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

func Notify(ctx context.Context, current string, w io.Writer, cachePath string) {
	c, ok := readCache(cachePath)
	if !ok || seams.now().Sub(c.CheckedAt) >= cacheTTL {
		if latest, err := latestVersion(ctx); err == nil {
			c.Latest = latest
		}
		c.CheckedAt = seams.now()
		writeCache(cachePath, c)
	}
	if !IsNewer(current, c.Latest) {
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
	if strict && dec.Decode(&struct{}{}) != io.EOF {
		return "", errInvalidRelease
	}
	return release.TagName, nil
}

func IsNewer(current, latest string) bool {
	cur, ok := parseVersion(current)
	if !ok {
		return false
	}
	lat, ok := parseVersion(latest)
	return ok && slices.Compare(cur[:], lat[:]) < 0
}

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
	var c cache
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &c) != nil {
		return cache{}, false
	}
	return c, true
}

func writeCache(path string, c cache) {
	data, err := json.Marshal(c)
	if err != nil || os.MkdirAll(filepath.Dir(path), appdata.DirMode) != nil {
		return
	}
	_ = os.WriteFile(path, data, appdata.FileMode)
}

func install(ctx context.Context, url string, launch func(context.Context, string, string) error) (err error) {
	dir, err := os.MkdirTemp("", "librus-update-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	setup := filepath.Join(dir, "librus-setup.exe")
	if err := cmp.Or(download(ctx, url, setup), ctx.Err()); err != nil {
		return err
	}
	return launch(ctx, setup, dir)
}

func download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "librus-cli")
	resp, err := seams.downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %s", resp.Status)
	}
	if resp.ContentLength > maxInstallerSize {
		return fmt.Errorf("download: size exceeds %d bytes", maxInstallerSize)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(file, io.LimitReader(resp.Body, maxInstallerSize+1))
	closeErr := file.Close()
	if err := cmp.Or(copyErr, closeErr); err != nil {
		return err
	}
	if n == 0 || n > maxInstallerSize || (resp.ContentLength >= 0 && n != resp.ContentLength) {
		return fmt.Errorf("download: invalid size %d", n)
	}
	return ctx.Err()
}

func run(ctx context.Context, current string, open func(context.Context, string) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tag, err := fetchReleaseTag(ctx, true)
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return "", err
	}
	if _, ok := parseVersion(tag); !ok || !releaseTagPattern.MatchString(tag) {
		return "", errInvalidRelease
	}
	if !IsNewer(current, tag) {
		return "", nil
	}
	url := releasesURL + "/download/" + tag + "/librus-setup.exe"
	if err = open(ctx, url); err == nil {
		return url, nil
	} else if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	return url, err
}
