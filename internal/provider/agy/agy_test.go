package agy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/squadrn/squadrn-cli/internal/provider"
)

// The test binary doubles as agy for the login probe (AGY_TEST_MODE selects the reply).
func TestMain(m *testing.M) {
	switch os.Getenv("AGY_TEST_MODE") {
	case "":
		os.Exit(m.Run())
	case "loggedout":
		fmt.Fprintln(os.Stderr, "Authentication required")
		time.Sleep(time.Minute)
		os.Exit(1)
	case "success":
		fmt.Println(`{"status":"SUCCESS","command":{"data":{"groups":[]}}}`)
	case "garbage":
		fmt.Println("hello")
	}
	os.Exit(0)
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func lookupIn(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestRestoreEnv(t *testing.T) {
	home := t.TempDir()
	for _, p := range []string{".config/gh/hosts.yml", ".npmrc", ".cargo/env", "go/bin/x", ".config/git/config"} {
		write(t, filepath.Join(home, filepath.FromSlash(p)))
	}
	got := restoreEnv(home, lookupIn(map[string]string{"GOPATH": "/mine", "CARGO_HOME": ""}))
	want := []string{
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, ".config", "git", "config"),
		"GH_CONFIG_DIR=" + filepath.Join(home, ".config", "gh"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"NPM_CONFIG_USERCONFIG=" + filepath.Join(home, ".npmrc"),
		"CARGO_HOME=" + filepath.Join(home, ".cargo"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("restoreEnv =\n%v\nwant\n%v", got, want)
	}
	// ~/.gitconfig wins over the XDG file; a parent XDG_CONFIG_HOME is where gh and git look.
	write(t, filepath.Join(home, ".gitconfig"))
	xdg := t.TempDir()
	write(t, filepath.Join(xdg, "gh", "config.yml"))
	got = restoreEnv(home, lookupIn(map[string]string{"XDG_CONFIG_HOME": xdg, "npm_config_userconfig": "/n"}))
	want = []string{
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, ".gitconfig"),
		"GH_CONFIG_DIR=" + filepath.Join(xdg, "gh"),
		"CARGO_HOME=" + filepath.Join(home, ".cargo"),
		"GOPATH=" + filepath.Join(home, "go"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("restoreEnv with XDG_CONFIG_HOME =\n%v\nwant\n%v", got, want)
	}
	if got := restoreEnv(t.TempDir(), lookupIn(nil)); len(got) != 0 {
		t.Errorf("restoreEnv of an empty home = %v", got)
	}
}

func TestEnv(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".gitconfig"))
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	t.Setenv("HOME", home)
	c := CLI{Home: home, ExtraEnv: []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=/hooks"}}
	get := func(env []string, k string) []string {
		var out []string
		for _, kv := range env {
			if key, v, _ := strings.Cut(kv, "="); envKey(key) == envKey(k) {
				out = append(out, v)
			}
		}
		return out
	}
	main := c.env("")
	if v := get(main, "HOME"); !slices.Equal(v, []string{home}) || len(get(main, "GIT_CONFIG_GLOBAL")) != 1 || get(main, "GIT_CONFIG_GLOBAL")[0] != "" {
		t.Errorf("main env changed: HOME %v, GIT_CONFIG_GLOBAL %v", v, get(main, "GIT_CONFIG_GLOBAL"))
	}
	dir := filepath.Join(home, ".agy-work")
	env := c.env(dir)
	for _, k := range homeVars {
		if v := get(env, k); !slices.Equal(v, []string{dir}) {
			t.Errorf("%s = %v, want %s once", k, v, dir)
		}
	}
	if v := get(env, "GIT_CONFIG_GLOBAL"); !slices.Equal(v, []string{filepath.Join(home, ".gitconfig")}) {
		t.Errorf("GIT_CONFIG_GLOBAL = %v", v)
	}
	if v := get(env, "GIT_CONFIG_VALUE_0"); !slices.Equal(v, []string{"/hooks"}) {
		t.Errorf("layer-2 entries lost: %v", v)
	}
}

func TestFileAuthAndLogout(t *testing.T) {
	home := t.TempDir()
	c := CLI{Home: home}
	dir := filepath.Join(home, ".agy-work")
	if s, err := c.Auth(context.Background(), dir); err != nil || s.LoggedIn {
		t.Fatalf("Auth without a token = %+v, %v", s, err)
	}
	tok := filepath.Join(dir, ".gemini", "antigravity-cli", "antigravity-oauth-token")
	write(t, tok)
	if s, err := c.Auth(context.Background(), dir); err != nil || !s.LoggedIn {
		t.Fatalf("Auth with a token = %+v, %v", s, err)
	}
	if got := c.LogoutFiles(dir); !slices.Equal(got, []string{tok}) {
		t.Errorf("LogoutFiles = %v", got)
	}
	if c.LogoutFiles("") != nil || c.LogoutHint(dir) != "" {
		t.Error("main has logout files, or another account a hint")
	}
	if h := c.LogoutHint(""); !strings.Contains(h, "/logout") {
		t.Errorf("LogoutHint(main) = %q", h)
	}
	if slices.Contains(c.LoginArgs(), "--disable-slash-commands") {
		t.Error("login disables slash commands")
	}
}

func TestKeyringLogin(t *testing.T) {
	home := t.TempDir()
	c := CLI{Home: home}
	dir := filepath.Join(home, ".agy-work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckCredentials(dir); err != nil {
		t.Fatalf("logged-out account: %v", err)
	}
	if err := c.recordLogin(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckCredentials(dir); err == nil || !strings.Contains(err.Error(), "OS keyring") {
		t.Fatalf("login without a token file: %v", err)
	}
	write(t, c.token(dir))
	if err := c.recordLogin(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckCredentials(dir); err != nil {
		t.Errorf("login with a token file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, keyringMarker)); !os.IsNotExist(err) {
		t.Errorf("marker left after a file login: %v", err)
	}
	if err := c.CheckCredentials(""); err != nil {
		t.Errorf("main: %v", err)
	}
}

func TestMainProbe(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := CLI{Bin: self, Home: t.TempDir()}
	t.Setenv("AGY_TEST_MODE", "loggedout")
	start := time.Now()
	s, err := c.Auth(context.Background(), "")
	if err != nil || s.LoggedIn {
		t.Fatalf("logged out: %+v, %v", s, err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("probe waited %v: agy was not killed on Authentication required", d)
	}
	t.Setenv("AGY_TEST_MODE", "success")
	if s, err := c.Auth(context.Background(), ""); err != nil || !s.LoggedIn {
		t.Fatalf("logged in: %+v, %v", s, err)
	}
	t.Setenv("AGY_TEST_MODE", "garbage")
	if _, err := c.Auth(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown reply: %v", err)
	}
}

func TestWatcherAcrossWrites(t *testing.T) {
	n := 0
	w := &watcher{needle: authRequired, found: func() { n++ }}
	for _, p := range []string{"Authen", "tication requ", "ired\n", "Authentication required"} {
		_, _ = w.Write([]byte(p))
	}
	if !w.seen() || n != 1 {
		t.Errorf("seen %v, found called %d times", w.seen(), n)
	}
}

func TestAccountNotices(t *testing.T) {
	c := CLI{Home: t.TempDir()}
	if n := c.AccountNotices(""); len(n) != 0 {
		t.Errorf("main notices: %v", n)
	}
	n := c.AccountNotices(filepath.Join(c.Home, ".agy-work"))
	warned := slices.ContainsFunc(n, func(x provider.Notice) bool { return x.Warn && strings.Contains(x.Text, "share one login") })
	if len(n) == 0 || !strings.Contains(n[0].Text, "HOME") || warned != sharedKeyring {
		t.Errorf("notices = %+v (shared keyring %v)", n, sharedKeyring)
	}
}
