//go:build windows

package agy

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"github.com/squadrn/squadrn-cli/internal/provider"
)

// homeVars are the variables that name the home dir: os.UserHomeDir, which agy uses, reads
// USERPROFILE on Windows; HOME is set too for the Unix tools (Git for Windows) agents run.
var homeVars = []string{"HOME", "USERPROFILE"}

// envKey is an environment variable's name as the platform compares it: Windows ignores case.
func envKey(k string) string { return strings.ToUpper(k) }

// lookPath finds agy.exe, a native binary: no shim re-parses its arguments.
func lookPath() (string, error) {
	bin, err := exec.LookPath("agy")
	if err != nil {
		return "", errNotInstalled
	}
	return bin, nil
}

// runChild runs bin as a child on the console and waits for it; on Windows that is run.
func runChild(bin string, argv, env []string) error { return run(bin, argv, env) }

// run starts bin as a child on the same console and waits for it. Windows has no exec(2);
// ctrl-c is the child's to handle, squadrn survives it to return the child's status.
func run(bin string, argv, env []string) error {
	cmd := exec.Command(bin, argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		for range sig { //nolint:revive // drained on purpose: the child handles ctrl-c
		}
	}()
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return provider.ExitStatus{Code: ee.ExitCode()}
	}
	return err
}
