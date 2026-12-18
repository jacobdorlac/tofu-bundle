package bundle

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"tofu-bundle/internal/discovery"
)

//go:embed launcher.sh
var launcher string

type Options struct {
	Source       string
	Platform     string
	Output       string
	Preview      bool
	IncludeRoots []string
	ExcludeRoots []string
	IncludeFiles []string
	Progress     io.Writer
}

type manifest struct {
	FormatVersion int      `json:"format_version"`
	TofuVersion   string   `json:"tofu_version"`
	Platform      string   `json:"platform"`
	Roots         []string `json:"roots"`
}

func Run(ctx context.Context, opts Options) ([]string, error) {
	switch opts.Platform {
	case "linux_amd64", "linux_arm64", "darwin_amd64", "darwin_arm64":
	default:
		return nil, fmt.Errorf("unsupported platform %q", opts.Platform)
	}
	if opts.Progress == nil {
		opts.Progress = io.Discard
	}
	if !opts.Preview {
		if !strings.HasSuffix(opts.Output, ".tar.gz") {
			return nil, fmt.Errorf("--output is required for builds and must end in .tar.gz")
		}
		if err := checkOutputs(opts.Output); err != nil {
			return nil, err
		}
	}
	work, err := os.MkdirTemp("", "tofu-bundle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	work, err = filepath.EvalSymlinks(work)
	if err != nil {
		return nil, err
	}
	source, err := stage(opts.Source, filepath.Join(work, "stage"), opts.IncludeFiles)
	if err != nil {
		return nil, fmt.Errorf("stage source: %w", err)
	}
	candidates, err := discovery.Candidates(source.dir)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no directories containing OpenTofu configuration found")
	}
	include, exclude, aliases, err := overrides(source.dir, candidates, opts.IncludeRoots, opts.ExcludeRoots)
	if err != nil {
		return nil, err
	}
	cli, err := findTofu()
	if err != nil {
		return nil, err
	}
	resolved := map[string]resolvedRoot{}
	descendants := map[string][]string{}
	for i, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := discovery.InputPath(filepath.ToSlash(candidate)); err != nil {
			return nil, err
		}
		fmt.Fprintf(opts.Progress, "Resolving %s\n", candidate)
		data := filepath.Join(work, "data", fmt.Sprint(i))
		result := resolveRoot(ctx, cli, source.dir, candidate, data)
		resolved[candidate] = result
		descendants[candidate] = result.localDirs
	}
	roots, err := discovery.Select(candidates, descendants, include, exclude)
	if err != nil {
		return nil, err
	}
	// Use the caller's path for a promoted symlink alias, while preparing the
	// canonical directory only once.
	selected := make([]string, 0, len(roots))
	rootPaths := map[string]string{}
	for _, root := range roots {
		paths := aliases[root]
		if len(paths) == 0 {
			paths = []string{filepath.ToSlash(root)}
		}
		for _, path := range paths {
			rootPaths[path] = root
			selected = append(selected, path)
		}
	}
	slices.Sort(selected)
	fmt.Fprintln(opts.Progress, "Selected roots")
	for _, path := range selected {
		fmt.Fprintf(opts.Progress, "  %s\n", path)
	}
	for _, path := range selected {
		root := rootPaths[path]
		if err := resolved[root].checkResolution(ctx, cli, filepath.Join(source.dir, root)); err != nil {
			return nil, fmt.Errorf("resolve root %q: %w", path, err)
		}
	}
	if opts.Preview {
		return selected, nil
	}

	assembled := filepath.Join(work, "bundle")
	mirror := filepath.Join(assembled, "providers")
	if err := os.MkdirAll(mirror, 0755); err != nil {
		return nil, err
	}
	localDirs := map[string]bool{}
	prepared := map[string]bool{}
	var preparationOrder []string
	for _, path := range selected {
		root := rootPaths[path]
		if prepared[root] {
			continue
		}
		fmt.Fprintf(opts.Progress, "Preparing %s\n", path)
		result := resolved[root]
		if err := prepareProviders(ctx, cli, filepath.Join(source.dir, root), result.data, mirror, opts.Platform, opts.Progress); err != nil {
			return nil, fmt.Errorf("prepare root %q: %w", path, err)
		}
		for _, dir := range result.localDirs {
			localDirs[dir] = true
		}
		prepared[root] = true
		preparationOrder = append(preparationOrder, root)
	}
	dest := filepath.Join(assembled, "source")
	if err := source.assemble(dest, localDirs); err != nil {
		return nil, fmt.Errorf("assemble source: %w", err)
	}
	for _, root := range preparationOrder {
		if err := resolved[root].assembleModules(source.dir, dest, root); err != nil {
			return nil, fmt.Errorf("assemble modules for root %q: %w", root, err)
		}
	}
	fmt.Fprintf(opts.Progress, "Downloading OpenTofu for %s\n", opts.Platform)
	version, err := installRelease(ctx, cli, work, filepath.Join(assembled, "libexec", "tofu"), opts.Platform)
	if err != nil {
		return nil, fmt.Errorf("package OpenTofu release: %w", err)
	}
	if err := writeFile(filepath.Join(assembled, "bin", "tofu"), strings.NewReader(launcher), 0755); err != nil {
		return nil, err
	}
	info := manifest{FormatVersion: 1, TofuVersion: version, Platform: opts.Platform, Roots: selected}
	if err := writeJSON(filepath.Join(assembled, "bundle.json"), info); err != nil {
		return nil, err
	}
	if err := writeArchive(ctx, assembled, opts.Output); err != nil {
		return nil, err
	}
	return []string{opts.Output, opts.Output + ".sha256"}, nil
}

func overrides(source string, candidates, includes, excludes []string) (include, exclude []string, aliases map[string][]string, err error) {
	known := map[string]bool{}
	for _, dir := range candidates {
		known[dir] = true
	}
	aliases = map[string][]string{}
	for _, path := range includes {
		dir, err := rootOverride(source, known, path)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("include root %q: %w", path, err)
		}
		if !slices.Contains(aliases[dir], path) {
			include = append(include, dir)
			aliases[dir] = append(aliases[dir], path)
		}
	}
	for _, path := range excludes {
		dir, err := rootOverride(source, known, path)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("exclude root %q: %w", path, err)
		}
		if len(aliases[dir]) > 0 {
			return nil, nil, nil, fmt.Errorf("conflicting root overrides for %q", dir)
		}
		exclude = append(exclude, dir)
	}
	return include, exclude, aliases, nil
}
