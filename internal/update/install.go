package update

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const maxInstallerSize = 128 << 20

var downloadClient = &http.Client{Timeout: 5 * time.Minute}

func install(ctx context.Context, url string, launch func(context.Context, string, string) error) error {
	dir, err := os.MkdirTemp("", "librus-update-*")
	if err != nil {
		return err
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = os.RemoveAll(dir)
		}
	}()
	setup := filepath.Join(dir, "librus-setup.exe")
	if err := download(ctx, url, setup); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := launch(ctx, setup, dir); err != nil {
		return err
	}
	handedOff = true
	return nil
}

func download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "librus-cli")
	resp, err := downloadClient.Do(req)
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
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n == 0 || n > maxInstallerSize || (resp.ContentLength >= 0 && n != resp.ContentLength) {
		return fmt.Errorf("download: invalid size %d", n)
	}
	return ctx.Err()
}
