//go:build !linux

package ptp

func raiseBindCapability() error { return nil }
