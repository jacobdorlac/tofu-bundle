# CLI and archive reference

## Builder CLI

```text
tofu-bundle [flags] [SOURCE_DIR]
```

Place flags before the optional source directory. Building the bundler from source requires Go 1.27.5 or newer.

Use OpenTofu 1.13.12 or newer on `PATH`. The builder packages the same OpenTofu version it uses to prepare the bundle.

| Argument | Behavior |
| --- | --- |
| `SOURCE_DIR` | Source directory as it exists on disk. Defaults to the current directory. |
| `--list-roots` | Resolves and prints the selected roots in sorted order, one per line. Can download modules. Stops before provider preparation and archive creation. |
| `--platform OS_ARCH` | Target platform. Defaults to the builder's OS and architecture. Accepted values are `linux_amd64`, `linux_arm64`, `darwin_amd64`, and `darwin_arm64`. |
| `--output PATH` | Required for builds. The path must end in `.tar.gz` and its parent directory must exist. The build fails if the archive or its `.sha256` sidecar already exists. |
| `--include-root PATH` | Adds a configuration directory to the selected roots. It must resolve independently as a root. Repeatable. |
| `--exclude-root PATH` | Removes a configuration directory from the selected roots. Its configuration and lockfile can still be packaged. Repeatable. |
| `--include-file PATH` | Packages an additional regular file within the source tree. Repeatable. |

Use exact, slash-separated paths relative to `SOURCE_DIR` for root and file flags. Use `.` for the top-level root. Invalid paths, conflicting root overrides, and an empty root selection fail. Progress and errors go to standard error. A successful build prints the archive path and the sidecar path to standard output, in that order.

## Packaged inputs

| Input | Treatment |
| --- | --- |
| `.tf`, `.tf.json`, `.tofu`, `.tofu.json` | Packaged from the source tree, including configuration outside the selected roots. |
| `.terraform.lock.hcl` | Existing lockfiles are copied. Selected roots get a lockfile prepared for the target while keeping existing provider selections. |
| `terraform.tfvars`, `terraform.tfvars.json`, `*.auto.tfvars`, `*.auto.tfvars.json` | Staged for OpenTofu's automatic variable loading. Packaged only when explicitly included. |
| Other source-tree files | Packaged when named with `--include-file` and eligible as inputs. |
| Version-control and tool caches, state and plan artifacts, prior bundles | Excluded by the bundler's source filters. |

Use relative local module sources within the source tree. Resolved symlink targets must stay inside the applicable source or module-cache tree. Absolute filesystem module sources and `file:` module sources are unsupported. For the filename and directory exclusions, see [the source filter](../internal/discovery/roots.go).

## Archive layout

| Path | Contents |
| --- | --- |
| `bin/tofu` | POSIX shell launcher. Resolves bundle paths relative to its own location and forwards OpenTofu arguments. |
| `libexec/tofu` | Official OpenTofu release matching the builder's installed OpenTofu version, downloaded and checksum-verified for the target platform. |
| `providers/` | Filesystem mirror populated for the selected roots and target platform. |
| `source/` | Packaged configuration and supporting files at their source-relative paths. Roots with installed module entries have relocated module data under `.terraform/modules/`. |
| `bundle.json` | Manifest with `format_version` (currently `1`), `tofu_version`, `platform`, and `roots` (sorted source-relative paths). |

The adjacent `.sha256` file records the archive's SHA-256 checksum using its basename.

## Launcher environment

| Variable | Effect |
| --- | --- |
| `TF_CLI_CONFIG_FILE` | When unset, the launcher supplies a temporary OpenTofu configuration pointing at the bundle's provider mirror. When set, it passes the caller's value through. |
| `TF_DATA_DIR` | Passed through to OpenTofu. Leave unset for offline initialization with the packaged `.terraform/modules/` data. |

The offline workflow covers dependency initialization with `-backend=false` and configuration validation. Cloud API access, state transfer, and offline planning or applying are outside that scope.
