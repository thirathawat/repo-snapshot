// Command repo-snapshot downloads the files of a Git repository without its history.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/thirathawat/repo-snapshot/internal/checkout"
	"github.com/thirathawat/repo-snapshot/internal/remote"
)

const usage = `Download the files of a Git repository without its history, and print the commit's hash.

Usage:
  repo-snapshot [-ref NAME] URL DIR

URL is the address of the repository, and must start with https:// or http://.
DIR is the directory to write the files to. It must be empty or not exist.

Options:
`

type config struct {
	ref string
	url *url.URL
	dir string
}

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "repo-snapshot: %v\nRun \"repo-snapshot -help\" for usage.\n", escape(err.Error()))
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "repo-snapshot:", escape(err.Error()))
		os.Exit(1)
	}
}

// parseConfig reads command-line arguments and writes the usage to output if they ask for help.
func parseConfig(args []string, output io.Writer) (config, error) {
	var cfg config
	flags := flag.NewFlagSet("repo-snapshot", flag.ContinueOnError)
	// The caller reports errors, so only a request for help prints here.
	flags.SetOutput(io.Discard)
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usage) //nolint:errcheck // PrintDefaults ignores a failed write too.
		flags.PrintDefaults()
	}
	flags.StringVar(&cfg.ref, "ref", "HEAD", "download this branch, tag or full commit hash, by its `name`")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(output)
			flags.Usage()
		}
		return config{}, err
	}
	if flags.NArg() != 2 {
		return config{}, fmt.Errorf("want a URL and a directory, got %d arguments", flags.NArg())
	}
	if flags.Arg(1) == "" {
		return config{}, errors.New("the name of the directory is empty")
	}
	repoURL, err := remote.ParseURL(flags.Arg(0))
	if err != nil {
		return config{}, err
	}
	cfg.url, cfg.dir = repoURL, flags.Arg(1)
	return cfg, nil
}

// run downloads a snapshot, prints its commit to output and writes warnings to warnings.
func run(ctx context.Context, cfg config, output, warnings io.Writer) error {
	// Write checks this too, but only after the download.
	if err := checkout.CheckEmpty(cfg.dir); err != nil {
		return err
	}
	commit, objects, err := remote.Fetch(ctx, cfg.url, cfg.ref)
	if err != nil {
		return err
	}
	submodules, err := checkout.Write(ctx, objects, commit, cfg.dir)
	if err != nil {
		return err
	}
	for _, submodule := range submodules {
		if _, err := fmt.Fprintf(warnings, "repo-snapshot: warning: %q is a submodule, so its directory is empty\n", submodule); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(output, commit)
	return err
}

// escape replaces characters that a terminal could act on, because an error can contain text from the server or from
// an argument.
func escape(text string) string {
	var escaped strings.Builder
	for _, char := range text {
		if unicode.IsPrint(char) {
			escaped.WriteRune(char)
		} else {
			escaped.WriteString(strings.Trim(strconv.QuoteRune(char), "'"))
		}
	}
	return escaped.String()
}
