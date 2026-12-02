package fakeagent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Agy fakes Antigravity CLI. The account is HOME: ~/.agy-<name> for another account, whose real
// home is its parent (calls.log and held.txt go there), else the user's own (main). Like agy, every
// run creates <HOME>/.gemini/antigravity-cli. There are no auth commands:
//
//	-p /usage --output-format text   the login: writes the account's antigravity-oauth-token, or
//	                                 for main or with FAKE_AGY_KEYRING the shared "keyring"
//	                                 ($real/.fake-agy-keyring); exits 1 with FAKE_LOGIN_FAILS
//	-p /usage --output-format json   the quota with "status":"SUCCESS" when logged in; else
//	                                 "Authentication required" on stderr at once, then a 60 s wait
//	                                 for an OAuth code, like agy
//
// Anything else is a session, which prints and logs home=<HOME|<real>> and the arguments, and
// the restored variables (GIT_CONFIG_GLOBAL, GH_CONFIG_DIR, …) that are set.
func Agy(args []string) int {
	home := os.Getenv("HOME")
	real, label := home, "<real>"
	if strings.HasPrefix(filepath.Base(home), ".agy-") {
		real, label = filepath.Dir(home), home
		_ = os.Setenv("HOME", real) // logCall and session write to the real home
	}
	state := filepath.Join(home, ".gemini", "antigravity-cli")
	_ = os.MkdirAll(state, 0o700)
	token := filepath.Join(state, "antigravity-oauth-token")
	keyring := filepath.Join(real, ".fake-agy-keyring")
	loggedIn := exists(keyring) || label != "<real>" && exists(token)
	cmd := strings.Join(args, " ")
	switch cmd {
	case "--version":
		v := os.Getenv("FAKE_VERSION")
		if v == "" {
			v = "1.5.18"
		}
		fmt.Println(v)
	case "-p /usage --output-format text":
		loginWait()
		logCall("home=%s args=%s", label, cmd)
		if os.Getenv("FAKE_LOGIN_FAILS") != "" {
			fmt.Fprintln(os.Stderr, "Authentication required")
			return 1
		}
		if label == "<real>" || os.Getenv("FAKE_AGY_KEYRING") != "" {
			_ = os.WriteFile(keyring, []byte("fake\n"), 0o600)
		} else {
			_ = os.WriteFile(token, []byte(`{"token":"fake"}`), 0o600)
		}
		fmt.Println("Gemini Models: 100% left")
	case "-p /usage --output-format json":
		if !loggedIn {
			fmt.Fprintln(os.Stderr, "Authentication required")
			time.Sleep(60 * time.Second)
			fmt.Println(`{"status":"ERROR","error":"authentication failed or timed out"}`)
			return 1
		}
		fmt.Println(`{"status":"SUCCESS","command":{"data":{"groups":[]}}}`)
	default:
		var restored []string
		for _, k := range []string{"GIT_CONFIG_GLOBAL", "GH_CONFIG_DIR", "XDG_CONFIG_HOME", "NPM_CONFIG_USERCONFIG", "CARGO_HOME", "RUSTUP_HOME", "GOPATH"} {
			if v := os.Getenv(k); v != "" {
				restored = append(restored, k+"="+v)
			}
		}
		fmt.Printf("home=%s args=%s\n", label, cmd)
		fmt.Printf("env %s\n", strings.Join(restored, " "))
		logCall("home=%s pwd=%s args=%s", label, workdir(), cmd)
		return session("")
	}
	return 0
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
