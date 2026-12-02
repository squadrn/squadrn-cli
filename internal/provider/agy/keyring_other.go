//go:build !darwin

package agy

// sharedKeyring: the Secret Service (Linux) and the Credential Manager (Windows) do not depend on
// HOME, so agy may keep every account's login in one keyring entry (ADR 0016 §3, not verified).
const sharedKeyring = true
