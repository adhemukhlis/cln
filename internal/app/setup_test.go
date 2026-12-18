package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/adhemukhlis/cln/internal/brew"
)

// brewHost fakes a host where brew is installed at path once *installed is
// true; it is on PATH only if onPath is set.
func brewHost(goos, path string, onPath bool, installed *bool) brew.System {
	return brew.System{
		GOOS: goos,
		LookPath: func(string) (string, error) {
			if *installed && onPath {
				return path, nil
			}
			return "", errors.New("not found")
		},
		Executable: func(p string) bool { return *installed && p == path },
	}
}

func fakeFetch(context.Context, string) ([]byte, error) { return []byte("echo hi\n"), nil }

func TestSetupAlreadyInstalled(t *testing.T) {
	installed := true
	ran := false
	d := setupDeps{
		sys:   brewHost("darwin", "/opt/homebrew/bin/brew", true, &installed),
		euid:  0, // Even as root: nothing to install, so nothing to refuse.
		dir:   t.TempDir(),
		fetch: fakeFetch,
		run:   func(context.Context, brew.Command) error { ran = true; return nil },
	}
	var stdout bytes.Buffer
	if err := setup(t.Context(), &stdout, false, d); err != nil {
		t.Fatalf("error = %v", err)
	}
	if ran {
		t.Error("ran the installer although brew is installed")
	}
	if !strings.Contains(stdout.String(), "already installed: /opt/homebrew/bin/brew") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "shellenv") {
		t.Errorf("printed a PATH hint although brew is on PATH: %q", stdout.String())
	}
}

func TestSetupInstalls(t *testing.T) {
	installed := false
	var got brew.Command
	d := setupDeps{
		sys:   brewHost("darwin", "/opt/homebrew/bin/brew", false, &installed),
		euid:  501,
		dir:   t.TempDir(),
		fetch: fakeFetch,
		run: func(_ context.Context, c brew.Command) error {
			got = c
			installed = true
			return nil
		},
	}
	var stdout bytes.Buffer
	if err := setup(t.Context(), &stdout, true, d); err != nil {
		t.Fatalf("error = %v", err)
	}
	if got.Path != "/bin/bash" {
		t.Errorf("ran %+v, want /bin/bash", got)
	}
	out := stdout.String()
	for _, want := range []string{
		"installing Homebrew from " + brew.InstallURL,
		"Homebrew installed: /opt/homebrew/bin/brew",
		`eval "$(/opt/homebrew/bin/brew shellenv)"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q:\n%s", want, out)
		}
	}
}

func TestSetupRefuses(t *testing.T) {
	never := func(context.Context, brew.Command) error {
		t.Error("ran the installer")
		return nil
	}
	installed := false
	tests := []struct {
		name string
		goos string
		euid int
		want string
	}{
		{name: "root", goos: "darwin", euid: 0, want: "without sudo"},
		{name: "windows", goos: "windows", euid: -1, want: "not available on windows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := setupDeps{
				sys:   brewHost(tt.goos, "/opt/homebrew/bin/brew", false, &installed),
				euid:  tt.euid,
				dir:   t.TempDir(),
				fetch: fakeFetch,
				run:   never,
			}
			err := setup(t.Context(), &bytes.Buffer{}, false, d)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestSetupInstallerLeavesNoBrew(t *testing.T) {
	installed := false
	d := setupDeps{
		sys:   brewHost("linux", "/home/linuxbrew/.linuxbrew/bin/brew", false, &installed),
		euid:  1000,
		dir:   t.TempDir(),
		fetch: fakeFetch,
		run:   func(context.Context, brew.Command) error { return nil },
	}
	err := setup(t.Context(), &bytes.Buffer{}, false, d)
	if err == nil || !strings.Contains(err.Error(), "brew was not found") {
		t.Errorf("error = %v, want brew not found", err)
	}
}
