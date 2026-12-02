package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/squadrn/squadrn-cli/internal/config"
	"github.com/squadrn/squadrn-cli/internal/fsx"
	"github.com/squadrn/squadrn-cli/internal/proc"
	"github.com/squadrn/squadrn-cli/internal/provider"
)

// probeTimeout bounds the main account's login check: /usage answers in about 3 s.
const probeTimeout = 15 * time.Second

// authRequired is what agy prints on stderr at once without a login, before it waits 60 s for an
// OAuth code that will not come.
var authRequired = []byte("Authentication required")

// keyringMarker, in another account's dir, records that its last login succeeded without a token
// file: agy kept it in the OS keyring, which every account on the machine shares (ADR 0016 §3).
const keyringMarker = "." + config.Slug + "-keyring-login"

var googleLogin = provider.AuthStatus{LoggedIn: true, AuthMethod: "Google account"}

// Auth: agy has no auth status command. Another account is logged in when its token file exists
// (never read). Main keeps its login in the OS keyring, which cannot be read without a prompt,
// so agy answers: `-p /usage` costs no model request.
func (c CLI) Auth(ctx context.Context, configDir string) (provider.AuthStatus, error) {
	if configDir != "" {
		if fsx.IsFile(c.token(configDir)) {
			return googleLogin, nil
		}
		return provider.AuthStatus{}, nil
	}
	return c.probe(ctx)
}

// probe runs `agy -p /usage --output-format json` for the main account with stdin closed:
// "Authentication required" on stderr is a logout (agy is killed at once), a SUCCESS result a
// login, anything else unknown.
func (c CLI) probe(ctx context.Context) (provider.AuthStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	w := &watcher{needle: authRequired, found: cancel}
	out, err := proc.Output(ctx, proc.Options{Env: c.env(""), Stderr: w}, c.Bin, "-p", "/usage", "--output-format", "json")
	switch {
	case w.seen():
		return provider.AuthStatus{}, nil
	case succeeded(out):
		return googleLogin, nil
	case err == nil:
		err = errors.New("no SUCCESS status in its reply")
	}
	return provider.AuthStatus{}, fmt.Errorf("login status unknown: agy -p /usage: %w", err)
}

// succeeded reports a JSON reply whose status is SUCCESS.
func succeeded(out []byte) bool {
	var r struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(bytes.TrimSpace(out), &r) == nil && r.Status == "SUCCESS"
}

// watcher is a writer that calls found once what it is given contains needle.
type watcher struct {
	mu     sync.Mutex
	buf    []byte
	needle []byte
	hit    bool
	found  func()
}

func (w *watcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hit {
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	if bytes.Contains(w.buf, w.needle) {
		w.hit = true
		w.buf = nil
		w.found()
	} else if keep := len(w.needle) - 1; len(w.buf) > keep {
		w.buf = w.buf[len(w.buf)-keep:]
	}
	return len(p), nil
}

func (w *watcher) seen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hit
}

// recordLogin notes, after a login of another account that agy reported as done, whether the
// token landed in the account (CheckCredentials).
func (c CLI) recordLogin(configDir string) error {
	marker := filepath.Join(configDir, keyringMarker)
	if fsx.IsFile(c.token(configDir)) {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return fsx.WriteBytes(marker, []byte("agy logged in without writing antigravity-oauth-token here: the login is in the OS keyring.\n"), 0o600)
}

// CheckCredentials reports another account whose last login went to the OS keyring instead of its
// token file: every agy account on the machine then shares that login.
func (c CLI) CheckCredentials(configDir string) error {
	if configDir == "" || fsx.IsFile(c.token(configDir)) || !fsx.IsFile(filepath.Join(configDir, keyringMarker)) {
		return nil
	}
	return errors.New("the last login went to the OS keyring, not to " + filepath.Base(c.token(configDir)) + " in the account: every agy account on this machine shares it")
}
