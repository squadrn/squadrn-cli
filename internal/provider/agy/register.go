package agy

import (
	"github.com/squadrn/squadrn-cli/internal/provider"
)

var (
	_ provider.Agent           = CLI{}
	_ provider.FileLogout      = CLI{}
	_ provider.LogoutHinter    = CLI{}
	_ provider.CredentialStore = CLI{}
	_ provider.Diagnoser       = CLI{}
	_ provider.GuardInstaller  = CLI{}
	_ provider.GuardHook       = Guard{}
	_ provider.GuardReplier    = Guard{}
)

func init() {
	provider.Register(provider.Antigravity.ID, provider.Driver{
		New: func(extraEnv []string) (provider.Agent, error) {
			c, err := Find()
			if err != nil {
				return nil, err
			}
			c.ExtraEnv = extraEnv
			return c, nil
		},
		Guard: Guard{},
	})
}
