// Package brew installs Homebrew with its official install script.
package brew

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// InstallURL is Homebrew's official install script.
const InstallURL = "https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh"

// maxScriptBytes caps the downloaded script; the real one is a few dozen KB.
const maxScriptBytes = 5 << 20

// ErrRoot is returned when cln runs as root: Homebrew and its installer refuse
// root and ask for sudo themselves when they need it.
var ErrRoot = errors.New("homebrew refuses to run as root; run cln without sudo")

// System describes what Find may inspect on the host. Fields are functions so
// tests can fake them.
type System struct {
	GOOS string
	// LookPath resolves an executable on PATH (exec.LookPath).
	LookPath func(file string) (string, error)
	// Executable reports whether path is an executable regular file.
	Executable func(path string) bool
}

// Supported reports whether Homebrew can be installed on goos.
func Supported(goos string) error {
	switch goos {
	case "darwin", "linux":
		return nil
	default:
		return fmt.Errorf("homebrew is not available on %s", goos)
	}
}

// prefixes lists where the installer puts brew on goos, checked in order.
func prefixes(goos string) []string {
	switch goos {
	case "darwin":
		return []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"}
	case "linux":
		return []string{"/home/linuxbrew/.linuxbrew/bin/brew"}
	default:
		return nil
	}
}

// Find returns the brew executable: the one on PATH, else one in a default
// install prefix (installed but not yet added to the shell's PATH).
func Find(sys System) (path string, onPath, found bool) {
	if p, err := sys.LookPath("brew"); err == nil {
		return p, true, true
	}
	for _, p := range prefixes(sys.GOOS) {
		if sys.Executable(p) {
			return p, false, true
		}
	}
	return "", false, false
}

// Command is one process to run with the terminal attached.
type Command struct {
	Path string
	Args []string
	Env  []string // Added to the inherited environment.
}

// Fetcher downloads url and returns its body.
type Fetcher func(ctx context.Context, url string) ([]byte, error)

// Runner runs a command with the terminal attached, so the installer can ask
// for the sudo password and show its progress.
type Runner func(ctx context.Context, c Command) error

// Install downloads the official install script into dir and runs it with
// bash. With noninteractive set, the installer skips its "Press RETURN"
// prompt; sudo may still ask for a password.
func Install(ctx context.Context, dir string, noninteractive bool, fetch Fetcher, run Runner) (err error) {
	script, err := fetch(ctx, InstallURL)
	if err != nil {
		return fmt.Errorf("download Homebrew installer: %w", err)
	}
	path, err := writeScript(dir, script)
	if err != nil {
		return err
	}
	defer func() {
		if rmErr := os.Remove(path); rmErr != nil {
			err = errors.Join(err, fmt.Errorf("remove Homebrew installer: %w", rmErr))
		}
	}()

	var env []string
	if noninteractive {
		env = append(env, "NONINTERACTIVE=1")
	}
	if err := run(ctx, Command{Path: "/bin/bash", Args: []string{path}, Env: env}); err != nil {
		return fmt.Errorf("homebrew installer: %w", err)
	}
	return nil
}

// writeScript saves script to a new private file in dir and returns its path.
func writeScript(dir string, script []byte) (string, error) {
	f, err := os.CreateTemp(dir, "homebrew-install-*.sh")
	if err != nil {
		return "", fmt.Errorf("save Homebrew installer: %w", err)
	}
	_, writeErr := f.Write(script)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", fmt.Errorf("save Homebrew installer: %w", errors.Join(err, os.Remove(f.Name())))
	}
	return f.Name(), nil
}

// ErrNotInstalled is returned when an operation needs brew and none is found.
var ErrNotInstalled = errors.New("homebrew is not installed; run: cln setup")

// UpgradeSteps returns the maintenance commands, in order: refresh the
// package index, upgrade everything (casks that update themselves included),
// then drop unused dependencies and old versions. With noninteractive set,
// HOMEBREW_NO_ASK skips brew's confirmation; older brews ignore it.
func UpgradeSteps(brewPath string, noninteractive bool) []Command {
	var env []string
	if noninteractive {
		env = []string{"HOMEBREW_NO_ASK=1"}
	}
	steps := [][]string{
		{"update"},
		{"upgrade", "--greedy"},
		{"autoremove"},
		{"cleanup", "--prune=all"},
	}
	cmds := make([]Command, 0, len(steps))
	for _, args := range steps {
		cmds = append(cmds, Command{Path: brewPath, Args: args, Env: env})
	}
	return cmds
}

// String renders the command as a shell-like line.
func (c Command) String() string {
	return strings.Join(append([]string{c.Path}, c.Args...), " ")
}

// Fetch is the real Fetcher: an HTTP GET that requires a 200 response.
func Fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }() //nolint:errcheck // read-only body; a close error cannot corrupt what was read
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxScriptBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", url, err)
	}
	if len(body) > maxScriptBytes {
		return nil, fmt.Errorf("read %s: larger than %d bytes", url, maxScriptBytes)
	}
	return body, nil
}

// NewExec returns the real Runner, wired to the given terminal streams.
func NewExec(stdin io.Reader, stdout, stderr io.Writer) Runner {
	return func(ctx context.Context, c Command) error {
		cmd := exec.CommandContext(ctx, c.Path, c.Args...) //nolint:gosec // commands come from Install and UpgradeSteps: bash or the found brew, with fixed args
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		cmd.Env = append(os.Environ(), c.Env...)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", c.Path, err)
		}
		return nil
	}
}

// HostSystem returns a System backed by the real host.
func HostSystem(goos string) System {
	return System{
		GOOS:     goos,
		LookPath: exec.LookPath,
		Executable: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
		},
	}
}
