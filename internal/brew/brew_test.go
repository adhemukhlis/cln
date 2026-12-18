package brew

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// fakeSystem builds a System with brew on PATH at onPath (empty: not on PATH)
// and the given executable files.
func fakeSystem(goos, onPath string, executables ...string) System {
	return System{
		GOOS: goos,
		LookPath: func(file string) (string, error) {
			if file == "brew" && onPath != "" {
				return onPath, nil
			}
			return "", errors.New("not found")
		},
		Executable: func(path string) bool { return slices.Contains(executables, path) },
	}
}

// assertEmptyDir fails the test when dir holds any entry.
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Errorf("install script left behind in %s: %v", dir, entries)
	}
}

func TestSupported(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		if err := Supported(goos); err != nil {
			t.Errorf("Supported(%q) = %v, want nil", goos, err)
		}
	}
	if err := Supported("windows"); err == nil {
		t.Error("Supported(windows) = nil, want an error")
	}
}

func TestFind(t *testing.T) {
	tests := []struct {
		name       string
		sys        System
		wantPath   string
		wantOnPath bool
		wantFound  bool
	}{
		{
			name:       "on PATH wins",
			sys:        fakeSystem("darwin", "/custom/bin/brew", "/opt/homebrew/bin/brew"),
			wantPath:   "/custom/bin/brew",
			wantOnPath: true,
			wantFound:  true,
		},
		{
			name:      "apple silicon prefix, not on PATH",
			sys:       fakeSystem("darwin", "", "/opt/homebrew/bin/brew", "/usr/local/bin/brew"),
			wantPath:  "/opt/homebrew/bin/brew",
			wantFound: true,
		},
		{
			name:      "intel prefix",
			sys:       fakeSystem("darwin", "", "/usr/local/bin/brew"),
			wantPath:  "/usr/local/bin/brew",
			wantFound: true,
		},
		{
			name:      "linux prefix",
			sys:       fakeSystem("linux", "", "/home/linuxbrew/.linuxbrew/bin/brew"),
			wantPath:  "/home/linuxbrew/.linuxbrew/bin/brew",
			wantFound: true,
		},
		{
			name: "darwin prefix ignored on linux",
			sys:  fakeSystem("linux", "", "/opt/homebrew/bin/brew"),
		},
		{
			name: "missing",
			sys:  fakeSystem("darwin", ""),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, onPath, found := Find(tt.sys)
			if path != tt.wantPath || onPath != tt.wantOnPath || found != tt.wantFound {
				t.Errorf("Find() = (%q, %v, %v), want (%q, %v, %v)",
					path, onPath, found, tt.wantPath, tt.wantOnPath, tt.wantFound)
			}
		})
	}
}

func TestInstall(t *testing.T) {
	for _, noninteractive := range []bool{false, true} {
		dir := t.TempDir()
		fetch := func(_ context.Context, url string) ([]byte, error) {
			if url != InstallURL {
				t.Errorf("fetched %q, want %q", url, InstallURL)
			}
			return []byte("echo install\n"), nil
		}
		var got Command
		run := func(_ context.Context, c Command) error {
			got = c
			script, err := os.ReadFile(c.Args[0])
			if err != nil {
				t.Fatalf("read script: %v", err)
			}
			if string(script) != "echo install\n" {
				t.Errorf("script = %q", script)
			}
			return nil
		}

		if err := Install(t.Context(), dir, noninteractive, fetch, run); err != nil {
			t.Fatalf("Install() error = %v", err)
		}
		if got.Path != "/bin/bash" || len(got.Args) != 1 || !strings.HasPrefix(got.Args[0], dir) {
			t.Errorf("ran %+v, want /bin/bash <script in %s>", got, dir)
		}
		if hasEnv := slices.Contains(got.Env, "NONINTERACTIVE=1"); hasEnv != noninteractive {
			t.Errorf("noninteractive=%v: env = %v", noninteractive, got.Env)
		}
		assertEmptyDir(t, dir)
	}
}

func TestInstallErrors(t *testing.T) {
	ok := func(context.Context, string) ([]byte, error) { return []byte("x"), nil }
	failFetch := func(context.Context, string) ([]byte, error) { return nil, errors.New("offline") }
	ran := false
	run := func(context.Context, Command) error { ran = true; return nil }
	failRun := func(context.Context, Command) error { return errors.New("exit status 1") }

	if err := Install(t.Context(), t.TempDir(), false, failFetch, run); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("fetch failure: error = %v", err)
	}
	if ran {
		t.Error("ran the installer after the download failed")
	}

	dir := t.TempDir()
	if err := Install(t.Context(), dir, false, ok, failRun); err == nil || !strings.Contains(err.Error(), "exit status 1") {
		t.Errorf("run failure: error = %v", err)
	}
	assertEmptyDir(t, dir)
}

func TestUpgradeSteps(t *testing.T) {
	got := UpgradeSteps("/opt/homebrew/bin/brew", true)
	want := []string{
		"/opt/homebrew/bin/brew update",
		"/opt/homebrew/bin/brew upgrade --greedy",
		"/opt/homebrew/bin/brew autoremove",
		"/opt/homebrew/bin/brew cleanup --prune=all",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d steps, want %d", len(got), len(want))
	}
	for i, c := range got {
		if c.String() != want[i] {
			t.Errorf("step %d = %q, want %q", i, c, want[i])
		}
		if !slices.Equal(c.Env, []string{"HOMEBREW_NO_ASK=1"}) {
			t.Errorf("step %d env = %v", i, c.Env)
		}
	}
	for _, c := range UpgradeSteps("brew", false) {
		if len(c.Env) != 0 {
			t.Errorf("interactive step %q env = %v, want none", c, c.Env)
		}
	}
}

func TestFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		if _, err := w.Write([]byte("#!/bin/bash\n")); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer srv.Close()

	body, err := Fetch(t.Context(), srv.URL+"/install.sh")
	if err != nil || string(body) != "#!/bin/bash\n" {
		t.Errorf("Fetch() = %q, %v", body, err)
	}
	if _, err := Fetch(t.Context(), srv.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("Fetch(missing) error = %v, want 404", err)
	}
}
