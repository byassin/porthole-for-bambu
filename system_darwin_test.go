package main

// The tests leave the Keychain alone.
func init() { appKey = func() ([]byte, error) { return make([]byte, 32), nil } }
