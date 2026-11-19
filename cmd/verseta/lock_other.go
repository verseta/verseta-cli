//go:build !unix

package main

// lockFile is a no-op where there is no flock: two processes refreshing at the same moment rely on the server's
// one-minute grace for a replaced refresh token.
func lockFile(string) (unlock func(), err error) { return func() {}, nil }
