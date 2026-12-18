package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"tofu-bundle/internal/bundle"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts := bundle.Options{Source: ".", Progress: stderr}
	flags := flag.NewFlagSet("tofu-bundle", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: tofu-bundle [flags] [SOURCE_DIR]")
		flags.PrintDefaults()
	}
	flags.StringVar(&opts.Platform, "platform", runtime.GOOS+"_"+runtime.GOARCH, "target OS_ARCH")
	flags.StringVar(&opts.Output, "output", "", "output .tar.gz path (required for builds)")
	flags.BoolVar(&opts.Preview, "list-roots", false, "print selected roots without preparing providers or writing an archive")
	flags.Func("include-root", "add a root relative to SOURCE_DIR (repeatable)", appendTo(&opts.IncludeRoots))
	flags.Func("exclude-root", "remove a root relative to SOURCE_DIR (repeatable)", appendTo(&opts.ExcludeRoots))
	flags.Func("include-file", "package a file relative to SOURCE_DIR (repeatable)", appendTo(&opts.IncludeFiles))
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
	}
	if flags.NArg() == 1 {
		opts.Source = flags.Arg(0)
	}
	lines, err := bundle.Run(ctx, opts)
	if err != nil {
		fmt.Fprintf(stderr, "tofu-bundle: %v\n", err)
		return 1
	}
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
	return 0
}

func appendTo(list *[]string) func(string) error {
	return func(value string) error {
		*list = append(*list, value)
		return nil
	}
}
