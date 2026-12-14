//go:build !windows

package main

func prepareNotificationThread() (func(), error) { return func() {}, nil }
