package discovery

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

func Config(name string) bool {
	return strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json") ||
		strings.HasSuffix(name, ".tofu") || strings.HasSuffix(name, ".tofu.json")
}

func AutoVars(name string) bool {
	return name == "terraform.tfvars" || name == "terraform.tfvars.json" ||
		strings.HasSuffix(name, ".auto.tfvars") || strings.HasSuffix(name, ".auto.tfvars.json")
}

const Lockfile = ".terraform.lock.hcl"

// Ignored identifies generated artifacts that cannot be used as source inputs.
func Ignored(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		switch part {
		case ".git", ".terraform", ".tofu", ".terragrunt-cache", "terraform.tfstate.d", ".terraform.tfstate.lock.info":
			return true
		}
		if strings.HasSuffix(part, ".tfstate") || strings.Contains(part, ".tfstate.") ||
			strings.HasSuffix(part, ".tfplan") || strings.HasSuffix(part, ".plan") ||
			strings.HasSuffix(part, ".tar.gz") || strings.HasSuffix(part, ".tar.gz.sha256") {
			return true
		}
	}
	return false
}

func InputPath(path string) (string, error) {
	if !fs.ValidPath(path) || strings.ContainsAny(path, "\x00\r\n") || Ignored(path) {
		return "", fmt.Errorf("invalid source-relative path %q", path)
	}
	return filepath.FromSlash(path), nil
}

// Relative returns the path beneath base, including "." for base itself.
func Relative(base, path string) (string, bool) {
	rel, err := filepath.Rel(base, path)
	return rel, err == nil && filepath.IsLocal(rel)
}

func Candidates(root string) ([]string, error) {
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && Config(entry.Name()) {
			dir, _ := filepath.Rel(root, filepath.Dir(path))
			found[dir] = true
		}
		return nil
	})
	return sorted(found), err
}

// Select chooses roots from paths and the local descendants resolved for each path.
func Select(candidates []string, descendants map[string][]string, includes, excludes []string) ([]string, error) {
	roots := make(map[string]bool, len(candidates)+len(includes))
	for _, candidate := range candidates {
		roots[candidate] = true
	}
	for _, children := range descendants {
		for _, child := range children {
			delete(roots, child)
		}
	}
	for _, excluded := range excludes {
		delete(roots, excluded)
	}
	for _, included := range includes {
		roots[included] = true
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("no root modules selected")
	}
	return sorted(roots), nil
}

func sorted(paths map[string]bool) []string {
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}
	sort.Strings(result)
	return result
}
