package app

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"runtime"

	"github.com/adhemukhlis/cln/internal/brew"
)

// brewDeps are the host dependencies of `cln setup` and `cln upgrade`, injected for tests.
type brewDeps struct {
	sys   brew.System
	euid  int
	dir   string // Where the install script is saved while it runs.
	fetch brew.Fetcher
	run   brew.Runner
}

// runSetup implements `cln setup`: it installs Homebrew when it is missing.
// It does not need `cln init` and never touches the working directory.
func runSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("cln setup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	yes := flags.Bool("yes", false, "install without the installer's confirmation prompt")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return ErrUsage
	}
	return setup(ctx, stdout, *yes, brewDeps{
		sys:   brew.HostSystem(runtime.GOOS),
		euid:  os.Geteuid(),
		dir:   os.TempDir(),
		fetch: brew.Fetch,
		run:   brew.NewExec(stdin, stdout, stderr),
	})
}

// setup is runSetup with the host dependencies injected.
func setup(ctx context.Context, stdout io.Writer, yes bool, d brewDeps) error {
	if err := brew.Supported(d.sys.GOOS); err != nil {
		return err
	}
	p := printer{w: stdout}
	if path, onPath, found := brew.Find(d.sys); found {
		p.printf("Homebrew already installed: %s\n", path)
		printShellHint(&p, path, onPath)
		return p.err
	}
	if d.euid == 0 {
		return brew.ErrRoot
	}

	p.printf("installing Homebrew from %s\n", brew.InstallURL)
	if p.err != nil {
		return p.err
	}
	if err := brew.Install(ctx, d.dir, yes, d.fetch, d.run); err != nil {
		return err
	}
	path, onPath, found := brew.Find(d.sys)
	if !found {
		return errors.New("the Homebrew installer finished but brew was not found")
	}
	p.printf("Homebrew installed: %s\n", path)
	printShellHint(&p, path, onPath)
	return p.err
}

// printShellHint tells the user how to put brew on PATH when it is not yet.
func printShellHint(p *printer, path string, onPath bool) {
	if onPath {
		return
	}
	p.printf("brew is not on your PATH yet; add this line to your shell profile (e.g. ~/.zprofile):\n")
	p.printf("  eval \"$(%s shellenv)\"\n", path)
}
