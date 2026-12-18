package bundle

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

func installRelease(ctx context.Context, cli tofu, workspace, dest, platform string) (string, error) {
	out, err := cli.run(ctx, workspace, filepath.Join(workspace, "version"), "version", "-json")
	if err != nil {
		return "", err
	}
	var version struct {
		Value string `json:"terraform_version"`
	}
	if err := json.Unmarshal(out, &version); err != nil {
		return "", fmt.Errorf("read OpenTofu version: %w", err)
	}
	if !releaseVersion.MatchString(version.Value) {
		return "", fmt.Errorf("invalid OpenTofu release version %q", version.Value)
	}
	prefix := "tofu_" + version.Value + "_"
	name := prefix + platform + ".zip"
	base := "https://github.com/opentofu/opentofu/releases/download/v" + version.Value + "/"
	client := &http.Client{Timeout: 10 * time.Minute}
	sums, err := download(ctx, client, base+prefix+"SHA256SUMS")
	if err != nil {
		return "", err
	}
	expected, err := releaseChecksum(sums, name)
	sums.Close()
	if err != nil {
		return "", err
	}
	body, err := download(ctx, client, base+name)
	if err != nil {
		return "", err
	}
	defer body.Close()
	archive, err := os.CreateTemp(workspace, "release-*.zip")
	if err != nil {
		return "", err
	}
	defer os.Remove(archive.Name())
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(archive, hash), body)
	if err = errors.Join(err, archive.Close()); err != nil {
		return "", err
	}
	if actual := hex.EncodeToString(hash.Sum(nil)); actual != expected {
		return "", fmt.Errorf("release archive %s has SHA-256 %s, expected %s", name, actual, expected)
	}
	file, err := os.Open(archive.Name())
	if err != nil {
		return "", err
	}
	defer file.Close()
	reader, err := zip.NewReader(file, size)
	if err != nil {
		return "", err
	}
	for _, entry := range reader.File {
		if entry.Name == "tofu" && entry.Mode().IsRegular() {
			binary, err := entry.Open()
			if err != nil {
				return "", err
			}
			defer binary.Close()
			return version.Value, writeFile(dest, binary, 0755)
		}
	}
	return "", fmt.Errorf("release archive %s does not contain a tofu executable", name)
}

func download(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		resp, requestErr := client.Do(req)
		if requestErr != nil {
			err = requestErr
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return resp.Body, nil
		}
		resp.Body.Close()
		err = errors.New(resp.Status)
		if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			break
		}
	}
	return nil, fmt.Errorf("download %s: %w", url, err)
}

func releaseChecksum(input io.Reader, name string) (string, error) {
	scanner := bufio.NewScanner(input)
	var checksum string
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		decoded, err := hex.DecodeString(fields[0])
		if err != nil || len(decoded) != sha256.Size || checksum != "" {
			return "", fmt.Errorf("invalid or duplicate release checksum for %s", name)
		}
		checksum = strings.ToLower(fields[0])
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if checksum == "" {
		return "", fmt.Errorf("no release checksum for %s", name)
	}
	return checksum, nil
}
