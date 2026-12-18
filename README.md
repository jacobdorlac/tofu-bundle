# Standalone OpenTofu offline bundler

Build an archive on a connected machine, then initialize and validate its OpenTofu configurations on a disconnected Linux or macOS target. The archive includes OpenTofu, the source files, and the module and provider dependencies prepared for the selected roots.

- [Build your first offline bundle](docs/first-bundle.md) with a small sample configuration.
- [Bundle an existing source tree](docs/bundle-source.md) and use it on the target.
- [Run the verification suite](docs/run-verification.md) for local, offline release, and Floci tests.
- [CLI and archive format](docs/reference.md) for flags, inputs, targets, and verification status.
- [How offline bundles work](docs/how-it-works.md) for discovery, staging, and relocation.
