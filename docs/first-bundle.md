# Build your first offline bundle

In this tutorial, you'll package a small OpenTofu configuration and initialize it from an extracted copy. Use a connected Linux or macOS machine with Go 1.27.5 or newer, [OpenTofu](reference.md#builder-cli) on `PATH`, and the usual shell and archive utilities. The builder downloads the official OpenTofu release even for this provider-free example.

## Create a configuration and preview its root

Run these commands from the `tofu-bundle` project directory.

```sh
lesson=$(mktemp -d)
mkdir "$lesson/config"
cat > "$lesson/config/main.tf" <<'EOF'
output "greeting" {
  value = "Hello from the bundle"
}
EOF

go build -o "$lesson/tofu-bundle" ./cmd/tofu-bundle
"$lesson/tofu-bundle" --list-roots "$lesson/config"
```

The command prints `.` on standard output because the configuration is at the top of the supplied source directory. You may also see discovery progress on standard error.

## Build and extract the archive

```sh
"$lesson/tofu-bundle" --output "$lesson/lesson.tar.gz" "$lesson/config"
cd "$lesson"
shasum -a 256 -c lesson.tar.gz.sha256
mkdir extracted
tar -xzf lesson.tar.gz -C extracted
cd extracted
```

On systems with `sha256sum`, you can use `sha256sum -c lesson.tar.gz.sha256` for the checksum step.

## Initialize and validate the extracted root

You can disconnect after the archive is built. Run the launcher from the extracted directory. The top-level root `.` is now `source`.

```sh
unset TF_DATA_DIR TF_CLI_CONFIG_FILE
./bin/tofu -chdir=source init -backend=false
./bin/tofu -chdir=source validate
```

A successful `validate` confirms that OpenTofu can read the extracted configuration. When you're ready to package your own infrastructure, [bundle an existing source tree](bundle-source.md).
