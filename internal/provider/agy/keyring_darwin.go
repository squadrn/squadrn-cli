package agy

// sharedKeyring: with HOME set to an account dir, macOS has no default keychain, so agy writes
// the account's token file (observed, ADR 0016).
const sharedKeyring = false
