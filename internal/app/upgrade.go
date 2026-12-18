package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"

	"github.com/adhemukhlis/cln/internal/brew"
)

// runUpgrade implements `cln upgrade`: Homebrew maintenance (update, upgrade
// everything, autoremove, cleanup). It does not need `cln init` and never
// touches the working directory.
func runUpgrade(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("cln upgrade", flag.ContinueOnError)
	flags.SetOutput(stderr)
	yes := flags.Bool("yes", false, "upgrade without brew's confirmation prompt")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return ErrUsage
	}
	return upgrade(ctx, stdout, *yes, brewDeps{
		sys:  brew.HostSystem(runtime.GOOS),
		euid: os.Geteuid(),
		run:  brew.NewExec(stdin, stdout, stderr),
	})
}

// upgrade is runUpgrade with the host dependencies injected. It stops at the
// first failing step, like `a && b && c` in a shell.
func upgrade(ctx context.Context, stdout io.Writer, yes bool, d brewDeps) error {
	if err := brew.Supported(d.sys.GOOS); err != nil {
		return err
	}
	if d.euid == 0 {
		return brew.ErrRoot
	}
	path, _, found := brew.Find(d.sys)
	if !found {
		return brew.ErrNotInstalled
	}

	p := printer{w: stdout}
	steps := brew.UpgradeSteps(path, yes)
	for i, step := range steps {
		p.printf("==> [%d/%d] %s\n", i+1, len(steps), step)
		if p.err != nil {
			return p.err
		}
		if err := d.run(ctx, step); err != nil {
			return fmt.Errorf("brew %s failed: %w", step.Args[0], err)
		}
	}
	p.printf("Homebrew is up to date\n")
	return p.err
}
