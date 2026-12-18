package bundle

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"tofu-bundle/internal/discovery"
)

type stagedSource struct {
	dir   string
	extra map[string]bool
}

func stage(source, dest string, includes []string) (stagedSource, error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return stagedSource{}, err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return stagedSource{}, err
	}
	input, err := os.OpenRoot(source)
	if err != nil {
		return stagedSource{}, err
	}
	defer input.Close()
	staged := stagedSource{dir: dest, extra: map[string]bool{}}
	err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(source, path)
		if path == filepath.Dir(dest) || discovery.Ignored(rel) || (entry.IsDir() && rel != "." && isBundle(path)) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		name := entry.Name()
		required := discovery.Config(name) || discovery.AutoVars(name) || name == discovery.Lockfile
		if entry.Type()&os.ModeSymlink != 0 {
			resolved, err := resolveInside(source, path)
			if err != nil {
				if required {
					return fmt.Errorf("source file %q: %w", rel, err)
				}
				return nil
			}
			info, err := input.Stat(resolved)
			if err != nil {
				return err
			}
			if info.IsDir() {
				link, err := filepath.Rel(filepath.Dir(rel), resolved)
				if err != nil {
					return err
				}
				return os.Symlink(link, target)
			}
			if required {
				return copyInput(input, resolved, target)
			}
		} else if required {
			return copyInput(input, rel, target)
		}
		return nil
	})
	if err != nil {
		return stagedSource{}, err
	}
	for _, path := range includes {
		rel, err := discovery.InputPath(path)
		if err != nil {
			return stagedSource{}, err
		}
		resolved, err := resolveInside(source, filepath.Join(source, rel))
		if err != nil {
			return stagedSource{}, fmt.Errorf("include file %q: %w", path, err)
		}
		// Keep the requested filename, even when the input was a file symlink.
		parent, err := resolveInside(dest, filepath.Join(dest, filepath.Dir(rel)))
		if err != nil {
			return stagedSource{}, fmt.Errorf("include file %q: %w", path, err)
		}
		rel = filepath.Join(parent, filepath.Base(rel))
		if err := copyInput(input, resolved, filepath.Join(dest, rel)); err != nil {
			return stagedSource{}, fmt.Errorf("include file %q: %w", path, err)
		}
		staged.extra[rel] = true
	}
	return staged, nil
}

func isBundle(path string) bool {
	for _, file := range []string{"bundle.json", "bin/tofu", "libexec/tofu"} {
		info, err := os.Lstat(filepath.Join(path, file))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func resolveInside(base, path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, inside := discovery.Relative(base, resolved)
	if !inside {
		return "", fmt.Errorf("path %q resolves outside %q", path, base)
	}
	if discovery.Ignored(rel) {
		return "", fmt.Errorf("path %q resolves to excluded artifact %q", path, rel)
	}
	for parent := rel; parent != "."; parent = filepath.Dir(parent) {
		if isBundle(filepath.Join(base, parent)) {
			return "", fmt.Errorf("path %q resolves inside a prior bundle", path)
		}
	}
	return rel, nil
}

func copyInput(root *os.Root, path, dest string) error {
	// Check the type before opening, since opening a FIFO for reading can block.
	info, err := root.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", path)
	}
	input, err := root.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	return writeFile(dest, input, info.Mode().Perm()|0600)
}

func writeFile(dest string, input io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, input)
	return errors.Join(err, file.Close())
}

func (source stagedSource) assemble(dest string, localDirs map[string]bool) error {
	root, err := os.OpenRoot(source.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for dir := range localDirs {
		if err := os.MkdirAll(filepath.Join(dest, dir), 0755); err != nil {
			return err
		}
	}
	var links []string
	err = filepath.WalkDir(source.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(source.dir, path)
		if entry.Type()&os.ModeSymlink != 0 {
			links = append(links, rel)
		}
		if entry.Type().IsRegular() && (discovery.Config(entry.Name()) ||
			entry.Name() == discovery.Lockfile || source.extra[rel]) {
			return copyInput(root, rel, filepath.Join(dest, rel))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, rel := range links {
		link, err := os.Readlink(filepath.Join(source.dir, rel))
		if err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(dest, filepath.Dir(rel), link)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.Symlink(link, target); err != nil {
			return err
		}
	}
	return nil
}

func rootOverride(source string, candidates map[string]bool, path string) (string, error) {
	rel, err := discovery.InputPath(path)
	if err != nil {
		return "", err
	}
	canonical, err := resolveInside(source, filepath.Join(source, rel))
	if err != nil {
		return "", err
	}
	if !candidates[canonical] {
		return "", fmt.Errorf("%q does not contain OpenTofu configuration", path)
	}
	return canonical, nil
}

func isLocalModule(source string) bool {
	return source == "." || source == ".." ||
		strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../")
}
