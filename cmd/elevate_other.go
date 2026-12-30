//go:build !linux

package cmd

func ensureLinuxElevation() error { return nil }
