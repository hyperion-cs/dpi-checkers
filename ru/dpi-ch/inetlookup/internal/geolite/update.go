package geolite

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/updatefile"
)

const maxCsvBytes = 128_000_000

type stagedFile struct {
	dest   string
	url    string
	hash   string
	path   string
	backup string
}

func (p *Provider) update(ctx context.Context, force, repair bool) (*Data, error) {
	return updateFrom(ctx, p.options, force, repair, "https://api.github.com", "https://raw.githubusercontent.com")
}

func (file *stagedFile) prepareBackup() error {
	info, err := os.Lstat(file.dest)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return fmt.Errorf("%q is not a regular file", file.dest)
	}

	file.backup = file.path + ".previous"
	if err := os.Link(file.dest, file.backup); err == nil {
		return nil
	}
	return copyFile(file.dest, file.backup, info.Mode().Perm())
}

func (file stagedFile) restore() error {
	if file.backup == "" {
		return os.Remove(file.dest)
	}
	return os.Rename(file.backup, file.dest)
}

func updateFrom(ctx context.Context, options Options, force, repair bool, api, raw string) (*Data, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !force && !repair && !updateDue(options) {
		return nil, nil
	}
	if options.UpdateTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.UpdateTimeout)
		defer cancel()
	}
	asn, country, names := options.Dest.Asn, options.Dest.Region, options.Dest.Names
	if asn == country || asn == names || country == names {
		return nil, errors.New("GeoLite CSV destinations must be distinct")
	}
	repoPath := url.PathEscape(options.RepoOwner) + "/" + url.PathEscape(options.RepoName)
	revision, err := remoteRevision(ctx, api, repoPath, options.RepoBranch)
	if err != nil {
		return nil, err
	}
	parts := []stagedFile{{dest: asn}, {dest: country}, {dest: names}}
	for i, src := range [3]string{options.Remote.Asn, options.Remote.Region, options.Remote.Names} {
		hash, err := remoteHash(ctx, api, repoPath, src, revision)
		if err != nil {
			return nil, err
		}
		if !validGitSha(hash) {
			return nil, fmt.Errorf("invalid GeoLite file hash for %s", src)
		}
		parts[i].hash = hash
		parts[i].url = fmt.Sprintf("%s/%s/%s/%s", raw, repoPath, escapeUrlPath(revision), escapeUrlPath(src))
	}
	return refreshFiles(ctx, options, parts, force, repair)
}

func updateDue(options Options) bool {
	for _, path := range [3]string{options.Dest.Asn, options.Dest.Region, options.Dest.Names} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return true
		}
	}
	return updatefile.Due(options.Timestamp, options.UpdatePeriod)
}

func refreshFiles(ctx context.Context, options Options, files []stagedFile, force, repair bool) (*Data, error) {
	unchanged := false
	if !force && !repair {
		err := withFiles(ctx, options.DataDir, func() error {
			for _, part := range files {
				if verifyGitBlob(part.dest, part.hash) != nil {
					return nil
				}
			}
			unchanged = true
			return updatefile.Touch(options.Timestamp)
		})
		if err != nil || unchanged {
			return nil, err
		}
	}
	keepBackups := false
	defer func() {
		for _, f := range files {
			if f.path != "" {
				_ = os.Remove(f.path)
			}
			if !keepBackups && f.backup != "" {
				_ = os.Remove(f.backup)
			}
		}
	}()
	if err := stageParts(ctx, files); err != nil {
		return nil, err
	}

	staged := config.GeoliteCsvPaths{Asn: files[0].path, Region: files[1].path, Names: files[2].path}
	data, err := loadCsv(ctx, staged, nil)
	if err != nil {
		return nil, fmt.Errorf("validate GeoLite CSV: %w", err)
	}
	if options.DataDir != "" {
		if err := os.MkdirAll(options.DataDir, 0o755); err != nil {
			return nil, err
		}
	}
	var published *Data
	err = withFiles(ctx, options.DataDir, func() error {
		if !force && !repair && !updateDue(options) {
			return nil
		}
		for i := range files {
			if err := files[i].prepareBackup(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		publishErr, rollbackErr := publishFiles(files)
		if publishErr != nil {
			keepBackups = rollbackErr != nil
			return errors.Join(publishErr, rollbackErr)
		}
		if options.Read == options.Dest {
			published = data
		}
		return updatefile.Touch(options.Timestamp)
	})
	return published, err
}

func stageParts(ctx context.Context, files []stagedFile) error {
	for i := range files {
		dir := filepath.Dir(files[i].dest)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(dir, ".geolite-*.csv")
		if err != nil {
			return err
		}
		files[i].path = tmp.Name()
		if err := downloadToFile(ctx, files[i].url, tmp); err != nil {
			return err
		}
		if err := verifyGitBlob(files[i].path, files[i].hash); err != nil {
			return err
		}
	}
	return nil
}

// All downloads and backups are staged before any existing file is replaced.
// Undo completed replacements if a local rename fails during publication.
func publishFiles(files []stagedFile) (publishErr, rollbackErr error) {
	for i, file := range files {
		if err := os.Rename(file.path, file.dest); err != nil {
			for j := i - 1; j >= 0; j-- {
				if rErr := files[j].restore(); rErr != nil {
					rollbackErr = errors.Join(rollbackErr, rErr)
				}
			}
			return err, rollbackErr
		}
		files[i].path = ""
	}
	return nil, nil
}

func escapeUrlPath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func remoteRevision(ctx context.Context, base, repoPath, branch string) (string, error) {
	api := fmt.Sprintf("%s/repos/%s/git/ref/heads/%s", base, repoPath, escapeUrlPath(branch))
	var response struct {
		Object struct {
			Sha string `json:"sha"`
		}
	}
	if err := getGitHubJson(ctx, api, &response); err != nil {
		return "", err
	}
	if !validGitSha(response.Object.Sha) {
		return "", errors.New("invalid GeoLite source revision")
	}
	return response.Object.Sha, nil
}

func remoteHash(ctx context.Context, base, repoPath, path, revision string) (string, error) {
	attr := fmt.Sprintf("%s/repos/%s/contents/%s?ref=%s", base, repoPath, escapeUrlPath(path), url.QueryEscape(revision))
	var respRaw struct{ Sha string }
	if err := getGitHubJson(ctx, attr, &respRaw); err != nil {
		return "", err
	}
	return respRaw.Sha, nil
}

func getGitHubJson(ctx context.Context, target string, dst any) error {
	return inetutil.GetAndUnmarshal(ctx, target, dst, inetutil.HttpOpt{BrowserHeaders: true})
}

func validGitSha(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha1.Size
}

func verifyGitBlob(path, want string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	sum := sha1.New()
	fmt.Fprintf(sum, "blob %d\x00", info.Size())
	if _, err := io.Copy(sum, file); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != want {
		return fmt.Errorf("GeoLite hash mismatch for %s", filepath.Base(path))
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func downloadToFile(ctx context.Context, url string, dst *os.File) error {
	body, err := inetutil.OpenDownload(ctx, url, maxCsvBytes)
	if err != nil {
		dst.Close()
		return err
	}
	defer body.Close()
	n, err := io.Copy(dst, body)
	if err := errors.Join(err, dst.Close()); err != nil {
		return err
	}
	if n == 0 {
		return errors.New("downloaded CSV is empty")
	}
	return nil
}
