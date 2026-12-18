package app

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/adhemukhlis/cln/internal/brew"
)

// recordRuns returns a Runner that records each command line and fails on
// the command whose first arg is failOn (empty: never fails).
func recordRuns(ran, env *[]string, failOn string) brew.Runner {
	return func(_ context.Context, c brew.Command) error {
		*ran = append(*ran, c.String())
		*env = c.Env
		if c.Args[0] == failOn {
			return errors.New("exit status 1")
		}
		return nil
	}
}

func TestUpgrade(t *testing.T) {
	for _, yes := range []bool{false, true} {
		installed := true
		var ran, env []string
		d := brewDeps{
			sys:  brewHost("darwin", "/opt/homebrew/bin/brew", true, &installed),
			euid: 501,
			run:  recordRuns(&ran, &env, ""),
		}
		var stdout bytes.Buffer
		if err := upgrade(t.Context(), &stdout, yes, d); err != nil {
			t.Fatalf("yes=%v: error = %v", yes, err)
		}
		want := []string{
			"/opt/homebrew/bin/brew update",
			"/opt/homebrew/bin/brew upgrade --greedy",
			"/opt/homebrew/bin/brew autoremove",
			"/opt/homebrew/bin/brew cleanup --prune=all",
		}
		if !slices.Equal(ran, want) {
			t.Errorf("yes=%v: ran %v, want %v", yes, ran, want)
		}
		if noAsk := slices.Contains(env, "HOMEBREW_NO_ASK=1"); noAsk != yes {
			t.Errorf("yes=%v: env = %v", yes, env)
		}
		if out := stdout.String(); !strings.Contains(out, "[4/4]") || !strings.Contains(out, "up to date") {
			t.Errorf("yes=%v: stdout = %q", yes, out)
		}
	}
}

func TestUpgradeUsesBrewOffPath(t *testing.T) {
	installed := true
	var ran, env []string
	d := brewDeps{
		sys:  brewHost("linux", "/home/linuxbrew/.linuxbrew/bin/brew", false, &installed),
		euid: 1000,
		run:  recordRuns(&ran, &env, ""),
	}
	if err := upgrade(t.Context(), &bytes.Buffer{}, false, d); err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(ran) == 0 || !strings.HasPrefix(ran[0], "/home/linuxbrew/.linuxbrew/bin/brew ") {
		t.Errorf("ran %v, want the brew in the default prefix", ran)
	}
}

func TestUpgradeStopsAtFirstFailure(t *testing.T) {
	installed := true
	var ran, env []string
	d := brewDeps{
		sys:  brewHost("darwin", "/opt/homebrew/bin/brew", true, &installed),
		euid: 501,
		run:  recordRuns(&ran, &env, "upgrade"),
	}
	var stdout bytes.Buffer
	err := upgrade(t.Context(), &stdout, false, d)
	if err == nil || !strings.Contains(err.Error(), "brew upgrade failed") {
		t.Fatalf("error = %v, want brew upgrade failed", err)
	}
	if len(ran) != 2 {
		t.Errorf("ran %v, want to stop after upgrade", ran)
	}
	if strings.Contains(stdout.String(), "up to date") {
		t.Errorf("reported success after a failure: %q", stdout.String())
	}
}

func TestUpgradeRefuses(t *testing.T) {
	never := func(context.Context, brew.Command) error {
		t.Error("ran brew")
		return nil
	}
	tests := []struct {
		name      string
		goos      string
		euid      int
		installed bool
		want      error
		wantText  string
	}{
		{name: "not installed", goos: "darwin", euid: 501, want: brew.ErrNotInstalled},
		{name: "root", goos: "darwin", euid: 0, installed: true, want: brew.ErrRoot},
		{name: "windows", goos: "windows", euid: -1, wantText: "not available on windows"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installed := tt.installed
			d := brewDeps{
				sys:  brewHost(tt.goos, "/opt/homebrew/bin/brew", true, &installed),
				euid: tt.euid,
				run:  never,
			}
			err := upgrade(t.Context(), &bytes.Buffer{}, false, d)
			switch {
			case tt.want != nil && !errors.Is(err, tt.want):
				t.Errorf("error = %v, want %v", err, tt.want)
			case tt.wantText != "" && (err == nil || !strings.Contains(err.Error(), tt.wantText)):
				t.Errorf("error = %v, want it to mention %q", err, tt.wantText)
			}
		})
	}
}
