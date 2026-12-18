# How offline bundles work

The builder uses OpenTofu to resolve dependencies on a connected machine, then assembles a separate tree that can be relocated to the target. The supplied source directory stays untouched.

## Preview and build share discovery

The builder stages configuration from disk and uses a fresh OpenTofu data directory for each candidate. OpenTofu resolves candidate module trees, and the bundler uses the resulting module metadata to identify local child modules. Unreferenced directories such as examples can become roots. An explicit include can promote a reusable module if it also resolves on its own.

A candidate can fail on its own and still work as a child when its parent supplies the necessary inputs. The builder checks candidate failures against the final root selection. A selected root must resolve for either preview or build to succeed.

## Staging and packaging serve different purposes

The staging tree preserves source-relative paths and makes automatically loaded variable files available for dependency resolution. The assembled archive contains configuration, lockfiles, and explicitly included supporting files. Root selection controls what the builder prepares. Keeping the staged configuration available in the archive preserves relative local module paths even when a directory is excluded as a root.

## Module metadata survives relocation

For each selected root, the builder reuses its resolved module data and mirrors providers for the target. When the root has installed module entries, the builder copies the module cache under the root's `.terraform/modules/` directory and rewrites the directory fields in `modules.json` relative to that root. The configuration retains its module source addresses. This design relies on OpenTofu's module metadata, so the offline release test checks initialization after extraction at a different path.

The launcher locates the provider mirror relative to its own path and points OpenTofu at it by default. OpenTofu uses the packaged module data from the root's default data directory. Together these let the root initialize with backend access disabled.

See the [CLI and archive reference](reference.md) for the file layout and [Run the verification suite](run-verification.md) for the relocation test.
