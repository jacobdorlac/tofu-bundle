# Bundle an existing OpenTofu source tree

Use a connected builder with [OpenTofu](reference.md#builder-cli) on `PATH` and access to the required module and provider sources. To build the bundler from this project, use Go 1.27.5 or newer and run `go build -o tofu-bundle ./cmd/tofu-bundle` from the project directory.

## Preview and prepare roots

From the directory containing the built executable, set `source_dir` to your source tree and `platform` to the target's platform.

```sh
source_dir=/path/to/infra
platform=linux_amd64
./tofu-bundle --list-roots "$source_dir"
```

Preview can download modules to resolve dependencies. Review the roots on standard output. If you need to promote a reusable module or skip an example, use `--include-root` or `--exclude-root` and pass the same overrides to preview and build. Excluding a root skips dependency preparation for that root while leaving its configuration available to other roots.

Use `--include-file` for supporting files such as templates or root-local variable files that you want to ship. The builder stages automatically loaded variable files during dependency resolution. Include them explicitly or supply the same dependency-selection inputs on the target. Pass the same file flags to preview and build, especially if the files affect resolution.

## Build the archive

```sh
./tofu-bundle --platform "$platform" --output ./infra.tar.gz "$source_dir"
```

Add any overrides or file flags before `"$source_dir"`. Use an existing output directory and a `.tar.gz` filename. The builder refuses to overwrite the archive or its `.sha256` sidecar. Transfer both files together to the target.

## Initialize and validate a selected root

On the target, run these commands from the directory containing the transferred files. Use `sha256sum -c infra.tar.gz.sha256` if your system provides `sha256sum` instead of `shasum`.

```sh
shasum -a 256 -c infra.tar.gz.sha256
mkdir infra-bundle
tar -xzf infra.tar.gz -C infra-bundle
cd infra-bundle
```

Set `root` to a path printed by preview or recorded in `bundle.json`. For the top-level root, set `root=.`. Use the matching target platform for the bundled OpenTofu executable.

```sh
root='environments/prod' # Replace with one of your selected roots.
root_dir=source
if [ "$root" != "." ]; then
    root_dir="source/$root"
fi
unset TF_DATA_DIR TF_CLI_CONFIG_FILE
./bin/tofu -chdir="$root_dir" init -backend=false
./bin/tofu -chdir="$root_dir" validate
```

Leave `TF_DATA_DIR` unset so OpenTofu can use the packaged module cache. Leave `TF_CLI_CONFIG_FILE` unset to use the bundled provider mirror. If you supply your own OpenTofu CLI configuration, it replaces the launcher configuration and must make the required providers available.

Repeat for each root you need to validate. This procedure initializes dependencies with the backend disabled. See the [CLI and archive reference](reference.md) for the input and output rules.
