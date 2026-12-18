# Run the verification suite

Run these commands from the `tofu-bundle` project directory with Go 1.27.5 or newer.

## Run local tests

```sh
go test ./...
```

Put [OpenTofu](reference.md#builder-cli) on `PATH` to exercise root discovery and module resolution in the local fixtures. The release and Floci tests run when explicitly enabled.

## Verify an offline release bundle

Use a connected builder with OpenTofu on `PATH` and access to the OpenTofu releases, the provider registry, and the provider downloads. The test builds a bundle, closes the fixture module server, and extracts the archive at a new path. It runs `init -backend=false` and `validate` for every fixture root with networking disabled.

For a Linux target, use Docker with the ability to run the target architecture and access to the pinned `alpine:3.25.1` image. Set `TOFU_BUNDLE_TEST_PLATFORM` to choose the target.

```sh
TOFU_BUNDLE_TEST_RELEASE=1 TOFU_BUNDLE_TEST_PLATFORM=linux_amd64 \
  go test -count=1 -run '^TestOfflineRelease$' ./internal/bundle
```

For a macOS target, run on a matching macOS host with `sandbox-exec` available. Omit `TOFU_BUNDLE_TEST_PLATFORM` to use the host platform.

```sh
TOFU_BUNDLE_TEST_RELEASE=1 \
  go test -count=1 -run '^TestOfflineRelease$' ./internal/bundle
```

## Run the local S3 integration test

Use a connected builder with OpenTofu, Docker, and the AWS CLI available. The test builds for the host, starts the pinned `floci/floci:2.7.0` image, applies the extracted fixture with local state and test credentials, and checks that the bucket exists at the local endpoint.

```sh
TOFU_BUNDLE_TEST_FLOCI=1 \
  go test -count=1 -run '^TestFloci$' ./internal/bundle
```
