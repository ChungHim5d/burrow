//go:build !burrowtest

package main

// applyTestHarness and startTestHook are no-ops in normal builds. The
// burrowtest build tag adds UI test hooks for sandboxed screenshot runs only.
func (a *App) applyTestHarness() {}

func (a *App) startTestHook() {}

func setupDownloadsDir() (string, error) { return setupDownloadsDirReal() }
