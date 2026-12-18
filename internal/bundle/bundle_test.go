package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPreview(t *testing.T) {
	if _, err := exec.LookPath("tofu"); err != nil {
		t.Skip("OpenTofu is required")
	}
	source := t.TempDir()
	writeFixture(t, source, "main.tf", `
module "child" {
  source = "./linked-child"
  leaf_source = "./leaf"
}
module "dual" {
  source = "./dual"
}
`)
	writeFixture(t, source, "child/main.tofu", `
variable "leaf_source" {
  type = string
  const = true
}
module "leaf" {
  source = var.leaf_source
}
`)
	writeFixture(t, source, "child/leaf/main.tf", "")
	writeFixture(t, source, "dual/main.tf", "")
	writeFixture(t, source, "examples/nested/main.tf.json", "{}")
	writeFixture(t, source, "broken/main.tofu.json", `{"module":{"missing":{"source":"./missing"}}}`)
	writeFixture(t, source, ".terraform/modules/old/main.tf", "invalid")
	if err := os.Symlink(filepath.Join(source, "child"), filepath.Join(source, "linked-child")); err != nil {
		t.Fatal(err)
	}
	opts := Options{Source: source, Platform: "linux_amd64", Preview: true, ExcludeRoots: []string{"broken"}}
	checkRoots := func(want ...string) {
		t.Helper()
		got, err := Run(t.Context(), opts)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("roots = %v, error = %v, want %v", got, err, want)
		}
	}
	checkRoots(".", "examples/nested")
	opts.IncludeRoots = []string{"dual"}
	opts.ExcludeRoots = []string{"broken", "examples/nested"}
	checkRoots(".", "dual")
	opts.IncludeRoots = []string{"child"}
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), `root "child"`) {
		t.Fatalf("promoted module must resolve independently, got %v", err)
	}
	opts.IncludeRoots = []string{"broken"}
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("expected conflicting overrides, got %v", err)
	}
	opts.IncludeRoots = nil
	opts.ExcludeRoots = nil
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), `root "broken"`) ||
		!strings.Contains(err.Error(), "missing") {
		t.Fatalf("expected the failing selected root and dependency, got %v", err)
	}
}

func TestSourceSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	writeFixture(t, outside, "child/main.tf", "")
	writeFixture(t, outside, "secret.txt", "do not copy")
	source := t.TempDir()
	for _, path := range []string{"secret.txt", "child"} {
		if err := os.Symlink(filepath.Join(outside, path), filepath.Join(source, path)); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, source, "main.tf", `module "child" { source = "./child" }`)
	if _, err := stage(source, filepath.Join(t.TempDir(), "stage"), []string{"secret.txt"}); err == nil ||
		!strings.Contains(err.Error(), "resolves outside") {
		t.Fatalf("expected outside include to fail, got %v", err)
	}
	if _, err := exec.LookPath("tofu"); err != nil {
		t.Skip("OpenTofu is required to check module resolution")
	}
	opts := Options{Source: source, Platform: "linux_amd64", Preview: true}
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), `root "."`) ||
		!strings.Contains(err.Error(), "child") {
		t.Fatalf("expected the outside module to fail, got %v", err)
	}
}

func TestLauncher(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), `with spaces and "quotes" ${literal}`)
	if err := writeFile(filepath.Join(bundle, "bin/tofu"), strings.NewReader(launcher), 0755); err != nil {
		t.Fatal(err)
	}
	binary := "#!/bin/sh\nprintf '%s\\n' \"$PWD\" \"$@\"\ncat \"$TF_CLI_CONFIG_FILE\"\nexit 17\n"
	if err := writeFile(filepath.Join(bundle, "libexec/tofu"), strings.NewReader(binary), 0755); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	custom := filepath.Join(cwd, "custom.tfrc")
	writeFixture(t, cwd, "custom.tfrc", "custom config\n")
	for _, override := range []bool{false, true} {
		cmd := exec.CommandContext(t.Context(), filepath.Join(bundle, "bin/tofu"), "-chdir=somewhere else", "validate")
		cmd.Dir = cwd
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "TF_CLI_CONFIG_FILE=") && !strings.HasPrefix(entry, "PATH=") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		cmd.Env = append(cmd.Env, "PATH=/usr/bin:/bin")
		if override {
			cmd.Env = append(cmd.Env, "TF_CLI_CONFIG_FILE="+custom)
		}
		out, err := cmd.CombinedOutput()
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 17 {
			t.Fatalf("launcher exit = %v, output = %s", err, out)
		}
		prefix := cwd + "\n-chdir=somewhere else\nvalidate\n"
		if !strings.HasPrefix(string(out), prefix) {
			t.Fatalf("launcher changed cwd or arguments: %s", out)
		}
		if override && string(out) != prefix+"custom config\n" ||
			!override && !strings.Contains(string(out), `with spaces and \"quotes\" ${literal}/providers`) {
			t.Fatalf("launcher used unexpected config: %s", out)
		}
	}
}

func TestOfflineRelease(t *testing.T) {
	if os.Getenv("TOFU_BUNDLE_TEST_RELEASE") == "" {
		t.Skip("set TOFU_BUNDLE_TEST_RELEASE=1 to download a release and run the offline test")
	}
	platform := os.Getenv("TOFU_BUNDLE_TEST_PLATFORM")
	if platform == "" {
		platform = runtime.GOOS + "_" + runtime.GOARCH
	}
	const randomVersion = "3.9.1"
	const alpineImage = "alpine:3.25.1@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e"
	base := t.TempDir()
	source := filepath.Join(base, "source")
	selected := []string{"env/dev", "examples"}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	outer := zipFixture(t, map[string]string{
		"main.tf":        `module "local" { source = "./nested" }`,
		"nested/main.tf": fmt.Sprintf("module \"remote\" { source = %q }", server.URL+"/inner.zip"),
	})
	inner := zipFixture(t, map[string]string{"main.tf": `
terraform {
  required_providers {
    random = {
      source = "hashicorp/random"
      version = "~> 3.9.0"
    }
  }
}
resource "random_pet" "fixture" {}
`})
	mux.HandleFunc("/outer.zip", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "outer.zip", time.Time{}, bytes.NewReader(outer))
	})
	mux.HandleFunc("/inner.zip", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "inner.zip", time.Time{}, bytes.NewReader(inner))
	})
	writeFixture(t, source, "env/dev/main.tf", `
variable "origin" {
  type = string
  const = true
}
module "remote" { source = var.origin }
module "local" { source = "../../modules/local" }
`)
	writeFixture(t, source, "env/dev/terraform.tfvars", fmt.Sprintf("origin = %q", server.URL+"/outer.zip"))
	writeFixture(t, source, "examples/example.auto.tfvars.json", "{}")
	writeFixture(t, source, "env/dev/terraform.tfstate", "discard")
	writeFixture(t, source, "env/dev/preview.tfplan", "discard")
	writeFixture(t, source, "env/dev/.terraform/secret.txt", "discard")
	writeFixture(t, source, "env/dev/include.txt", "include")
	writeFixture(t, source, "env/dev/other.txt", "discard")
	writeFixture(t, source, "examples/main.tf.json", "{}")
	writeFixture(t, source, "modules/local/main.tofu", `output "ok" { value = true }`)
	lock := fmt.Sprintf("provider \"registry.opentofu.org/hashicorp/random\" {\n  version = %q\n}\n", randomVersion)
	writeFixture(t, source, "env/dev/.terraform.lock.hcl", lock)
	opts := Options{
		Source: source, Platform: platform, Preview: true,
		Output: filepath.Join(base, "fixture.tar.gz"), Progress: os.Stderr,
		IncludeFiles: []string{"env/dev/terraform.tfvars", "env/dev/include.txt"},
	}
	roots, err := Run(t.Context(), opts)
	if err != nil || !slices.Equal(roots, selected) {
		t.Fatalf("preview got %v, %v", roots, err)
	}
	opts.Preview = false
	outputs, err := Run(t.Context(), opts)
	if err != nil || !slices.Equal(outputs, []string{opts.Output, opts.Output + ".sha256"}) {
		t.Fatalf("build got %v, %v", outputs, err)
	}
	archive, err := os.ReadFile(opts.Output)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readFixture(t, base, "fixture.tar.gz.sha256"), fmt.Sprintf("%x  fixture.tar.gz\n", sha256.Sum256(archive)); got != want {
		t.Fatalf("checksum = %q, want %q", got, want)
	}
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("build must refuse to replace the archive: %v", err)
	}
	server.Close()
	if got := readFixture(t, source, "env/dev/.terraform.lock.hcl"); got != lock {
		t.Fatalf("source lockfile changed: %q", got)
	}
	extracted := filepath.Join(base, "relocated \"quotes\" ${literal}")
	if err := os.Mkdir(extracted, 0755); err != nil {
		t.Fatal(err)
	}
	runFixture(t, base, "tar", "-xzf", opts.Output, "-C", extracted)
	var info manifest
	if err := json.Unmarshal([]byte(readFixture(t, extracted, "bundle.json")), &info); err != nil {
		t.Fatal(err)
	}
	if info.Platform != platform || !slices.Equal(info.Roots, roots) || info.FormatVersion != 1 {
		t.Fatalf("unexpected manifest: %+v", info)
	}
	if got := readFixture(t, extracted, "source/env/dev/.terraform.lock.hcl"); !strings.Contains(got, fmt.Sprintf("version     = %q", randomVersion)) &&
		!strings.Contains(got, fmt.Sprintf("version = %q", randomVersion)) {
		t.Fatalf("build changed provider selection: %s", got)
	}
	readFixture(t, extracted, "source/env/dev/terraform.tfvars")
	readFixture(t, extracted, "source/env/dev/include.txt")
	readFixture(t, extracted, "source/examples/.terraform.lock.hcl")
	for _, rel := range []string{"env/dev/terraform.tfstate", "env/dev/preview.tfplan", "env/dev/.terraform/secret.txt",
		"env/dev/other.txt", "examples/example.auto.tfvars.json"} {
		if _, err := os.Stat(filepath.Join(extracted, "source", rel)); !os.IsNotExist(err) {
			t.Fatalf("excluded file %q present or inaccessible: %v", rel, err)
		}
	}
	for _, root := range selected {
		for _, arguments := range [][]string{{"init", "-backend=false", "-no-color"}, {"validate", "-no-color"}} {
			args := append([]string{"./bin/tofu", "-chdir=source/" + root}, arguments...)
			switch {
			case strings.HasPrefix(platform, "linux_"):
				containerDir := "/bundle/" + filepath.Base(extracted)
				docker := []string{"run", "--rm", "--network", "none", "--platform",
					strings.Replace(platform, "_", "/", 1), "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
					"-v", extracted + ":" + containerDir, "-w", containerDir, alpineImage}
				runFixture(t, base, "docker", append(docker, args...)...)
			case platform == runtime.GOOS+"_"+runtime.GOARCH:
				runFixture(t, extracted, "sandbox-exec", append([]string{"-p", "(version 1) (allow default) (deny network*)"}, args...)...)
			default:
				t.Fatalf("running the %s bundle requires a matching macOS host", platform)
			}
		}
	}
}

func TestFloci(t *testing.T) {
	if os.Getenv("TOFU_BUNDLE_TEST_FLOCI") == "" {
		t.Skip("set TOFU_BUNDLE_TEST_FLOCI=1 to verify an S3 bucket against Floci")
	}
	base := t.TempDir()
	opts := Options{
		Source: "testdata/floci", Platform: runtime.GOOS + "_" + runtime.GOARCH,
		Output: filepath.Join(base, "floci.tar.gz"), Progress: os.Stderr,
	}
	if _, err := Run(t.Context(), opts); err != nil {
		t.Fatal(err)
	}
	runFixture(t, base, "tar", "-xzf", opts.Output)

	const flociImage = "floci/floci:2.7.0@sha256:a1e100040c3930a17ac3cf475a26688bd9c11b87ddfed37a3064259312338687"
	id := strings.TrimSpace(runFixture(t, base, "docker", "run", "--rm", "-d",
		"-p", "127.0.0.1::4566", flociImage))
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "stop", id).CombinedOutput(); err != nil {
			t.Errorf("stop Floci: %v\n%s", err, out)
		}
	})
	endpoint := "http://" + strings.TrimSpace(runFixture(t, base, "docker", "port", id, "4566/tcp"))
	client := &http.Client{Timeout: time.Second}
	for deadline := time.Now().Add(30 * time.Second); ; {
		resp, err := client.Get(endpoint)
		if err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiting for Floci: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	t.Setenv("TF_VAR_floci_endpoint", endpoint)
	runFixture(t, base, "./bin/tofu", "-chdir=source", "init", "-backend=false", "-no-color")
	runFixture(t, base, "./bin/tofu", "-chdir=source", "apply", "-input=false", "-auto-approve", "-no-color")
	runFixture(t, base, "aws", "--no-cli-pager", "--region", "us-east-1", "--endpoint-url", endpoint,
		"s3api", "head-bucket", "--bucket", "tofu-bundle-floci-fixture")
}

func writeFixture(t *testing.T, root, path, content string) {
	t.Helper()
	if err := writeFile(filepath.Join(root, path), strings.NewReader(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, root, path string) string {
	t.Helper()
	value, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}

func zipFixture(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for path, content := range files {
		entry, err := writer.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func runFixture(t *testing.T, dir, executable string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), executable, args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", executable, args, err, output)
	}
	return string(output)
}
