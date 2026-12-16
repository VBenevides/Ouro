//go:build !linux

package git

func processStartIdentity(int) string { return "" }
