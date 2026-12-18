package bundle

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func checkOutputs(output string) error {
	parent := filepath.Dir(output)
	info, err := os.Stat(parent)
	if err != nil {
		return fmt.Errorf("output directory %q: %w", parent, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("output parent %q is not a directory", parent)
	}
	for _, path := range []string{output, output + ".sha256"} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("output %q already exists", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Write both files completely before publishing them. Hard links keep the
// no-overwrite guarantee even if another build races for the same output path.
func writeArchive(ctx context.Context, assembled, output string) error {
	archive, err := os.CreateTemp(filepath.Dir(output), ".tofu-bundle-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	hash := sha256.New()
	zipper := gzip.NewWriter(io.MultiWriter(archive, hash))
	writer := tar.NewWriter(zipper)
	err = archiveTree(ctx, writer, assembled)
	if err := errors.Join(err, writer.Close(), zipper.Close(), archive.Close()); err != nil {
		return fmt.Errorf("write bundle archive: %w", err)
	}
	sidecar, err := os.CreateTemp(filepath.Dir(output), ".tofu-bundle-*.sha256")
	if err != nil {
		return err
	}
	defer os.Remove(sidecar.Name())
	name := filepath.Base(output)
	prefix := ""
	if strings.ContainsAny(name, "\\\n") {
		prefix = "\\"
		name = strings.NewReplacer("\\", "\\\\", "\n", "\\n").Replace(name)
	}
	_, err = fmt.Fprintf(sidecar, "%s%x  %s\n", prefix, hash.Sum(nil), name)
	if err := errors.Join(err, sidecar.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(archive.Name(), output); err != nil {
		return err
	}
	if err := os.Link(sidecar.Name(), output+".sha256"); err != nil {
		return errors.Join(err, os.Remove(output))
	}
	return nil
}

func archiveTree(ctx context.Context, writer *tar.Writer, assembled string) error {
	return filepath.WalkDir(assembled, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == assembled {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var link string
		switch {
		case info.Mode().IsRegular(), entry.IsDir():
		case entry.Type()&os.ModeSymlink != 0:
			link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported archive entry %q", path)
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(assembled, path)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if entry.IsDir() {
			header.Name += "/"
		}
		if err := writer.WriteHeader(header); err != nil || !info.Mode().IsRegular() {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(writer, file)
		return errors.Join(err, file.Close())
	})
}
