package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"tofu-bundle/internal/discovery"
)

type tofu struct {
	path string
	env  []string
}

func findTofu() (tofu, error) {
	path, err := exec.LookPath("tofu")
	if err != nil {
		return tofu{}, fmt.Errorf("find installed OpenTofu: %w", err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return tofu{}, err
	}
	result := tofu{path: path}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		// Keep authentication, CLI configuration, and inputs. Own command
		// options and working data so caller defaults cannot change the build.
		if key == "TF_DATA_DIR" || key == "TF_PLUGIN_CACHE_DIR" || key == "TF_IN_AUTOMATION" ||
			key == "TF_INPUT" || key == "TF_CLI_ARGS" || strings.HasPrefix(key, "TF_CLI_ARGS_") {
			continue
		}
		if key == "TF_CLI_CONFIG_FILE" {
			_, value, _ := strings.Cut(item, "=")
			if value != "" {
				absolute, err := filepath.Abs(value)
				if err != nil {
					return tofu{}, err
				}
				item = key + "=" + absolute
			}
		}
		result.env = append(result.env, item)
	}
	result.env = append(result.env, "TF_IN_AUTOMATION=1", "TF_INPUT=0")
	return result, nil
}

func (t tofu) run(ctx context.Context, dir, data string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, t.path, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), t.env...), "PWD="+dir, "TF_DATA_DIR="+data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("tofu %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

type moduleRecord struct {
	Key     string
	Source  string
	Version string `json:",omitempty"`
	Dir     string
}

type moduleManifest struct {
	Modules []moduleRecord
}

type resolvedRoot struct {
	data           string
	manifest       moduleManifest
	localDirs      []string
	installedPaths []string
	warnings       []byte
	err            error
}

func resolveRoot(ctx context.Context, cli tofu, source, root, data string) resolvedRoot {
	result := resolvedRoot{data: data}
	dir := filepath.Join(source, root)
	output, err := cli.run(ctx, dir, data, "get", "-no-color")
	if err != nil {
		result.err = err
		return result
	}
	if bytes.Contains(output, []byte("Warning:")) {
		result.warnings = output
	}
	cache := filepath.Join(data, "modules")
	raw, err := os.ReadFile(filepath.Join(cache, "modules.json"))
	if errors.Is(err, os.ErrNotExist) {
		// Some OpenTofu versions omit the manifest for a root with no calls.
		return result
	}
	if err == nil {
		err = json.Unmarshal(raw, &result.manifest)
	}
	if err != nil {
		result.err = fmt.Errorf("read module metadata: %w", err)
		return result
	}
	records := map[string]moduleRecord{}
	for _, record := range result.manifest.Modules {
		if _, exists := records[record.Key]; exists {
			result.err = fmt.Errorf("duplicate module metadata for %q", record.Key)
			return result
		}
		records[record.Key] = record
	}
	rootRecord, exists := records[""]
	if !exists || filepath.Clean(rootRecord.Dir) != "." {
		result.err = fmt.Errorf("unexpected root directory in module metadata: %q", rootRecord.Dir)
		return result
	}
	result.installedPaths = make([]string, len(result.manifest.Modules))
	for i, record := range result.manifest.Modules {
		if record.Key == "" {
			continue
		}
		base := cache
		if isLocalModule(record.Source) {
			// A relative source in a downloaded package stays in the cache.
			base = source
			for parentKey := parentKeyOf(record.Key); parentKey != ""; parentKey = parentKeyOf(parentKey) {
				if !isLocalModule(records[parentKey].Source) {
					base = cache
					break
				}
			}
		}
		address := record.Source
		if _, after, ok := strings.Cut(address, "::"); ok {
			address = after
		}
		if filepath.IsAbs(address) || strings.HasPrefix(strings.ToLower(address), "file:") ||
			(address != record.Source && isLocalModule(address)) {
			result.err = errors.Join(result.err, fmt.Errorf("module %q uses non-relocatable filesystem source %q", record.Key, record.Source))
			continue
		}
		path := record.Dir
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, filepath.FromSlash(path))
		}
		relative, err := resolveInside(base, path)
		if err != nil {
			result.err = errors.Join(result.err, fmt.Errorf("module %q (%s): %w", record.Key, record.Source, err))
			continue
		}
		if base == source {
			result.localDirs = append(result.localDirs, relative)
		}
		result.installedPaths[i] = filepath.Join(base, relative)
	}
	return result
}

func (r resolvedRoot) checkResolution(ctx context.Context, cli tofu, dir string) error {
	if r.err != nil || len(r.warnings) == 0 {
		return r.err
	}
	// OpenTofu can downgrade static module-source errors to warnings during
	// get. Validate reports missing modules with no provider installation.
	// Clear developer provider overrides so the check cannot run their plugins.
	cli.env = append(slices.Clone(cli.env), "TF_CLI_CONFIG_FILE="+os.DevNull)
	output, err := cli.run(ctx, dir, r.data, "validate", "-json")
	if err == nil {
		return nil
	}
	var validation struct {
		Diagnostics []struct {
			Summary string
		}
	}
	if json.Unmarshal(output, &validation) != nil {
		return err
	}
	for _, diagnostic := range validation.Diagnostics {
		if diagnostic.Summary == "Module not installed" || diagnostic.Summary == "Module source has changed" {
			return fmt.Errorf("incomplete module resolution\n%s", bytes.TrimSpace(r.warnings))
		}
	}
	return nil
}

func parentKeyOf(key string) string {
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		return key[:i]
	}
	return ""
}

func (r resolvedRoot) assembleModules(source, dest, root string) error {
	if len(r.manifest.Modules) <= 1 {
		return nil
	}
	cache := filepath.Join(r.data, "modules")
	dir := filepath.Join(dest, root)
	moduleDir := filepath.Join(dir, ".terraform", "modules")
	if err := copyModuleCache(cache, moduleDir); err != nil {
		return err
	}
	for i, installed := range r.installedPaths {
		if installed == "" {
			continue
		}
		var target string
		if rel, inside := discovery.Relative(source, installed); inside {
			target = filepath.Join(dest, rel)
		} else {
			rel, _ := filepath.Rel(cache, installed)
			target = filepath.Join(moduleDir, rel)
		}
		relative, err := filepath.Rel(dir, target)
		if err != nil {
			return err
		}
		r.manifest.Modules[i].Dir = filepath.ToSlash(relative)
	}
	return writeJSON(filepath.Join(moduleDir, "modules.json"), r.manifest)
}

func copyModuleCache(cache, dest string) error {
	root, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	return filepath.WalkDir(cache, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(cache, path)
		if discovery.Ignored(rel) || rel == "modules.json" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dest, rel)
		switch {
		case entry.IsDir():
			return os.MkdirAll(target, 0755)
		case entry.Type().IsRegular():
			return copyInput(root, rel, target)
		case entry.Type()&os.ModeSymlink != 0:
			resolved, err := resolveInside(cache, path)
			if err != nil {
				return fmt.Errorf("module cache symlink %q: %w", rel, err)
			}
			link, err := filepath.Rel(filepath.Dir(rel), resolved)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		default:
			return fmt.Errorf("unsupported module cache entry %q", rel)
		}
	})
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, strings.NewReader(string(data)+"\n"), 0644)
}

func prepareProviders(ctx context.Context, cli tofu, dir, data, mirror, platform string, progress io.Writer) error {
	for _, args := range [][]string{
		{"providers", "mirror", "-no-color", "-platform=" + platform, mirror},
		{"providers", "lock", "-no-color", "-platform=" + platform, "-fs-mirror=" + mirror},
	} {
		out, err := cli.run(ctx, dir, data, args...)
		if err != nil {
			return err
		}
		progress.Write(out)
	}
	lockfile := filepath.Join(dir, discovery.Lockfile)
	if _, err := os.Stat(lockfile); errors.Is(err, os.ErrNotExist) {
		// OpenTofu does not write a lockfile for a provider-free root.
		return os.WriteFile(lockfile, nil, 0644)
	} else {
		return err
	}
}
