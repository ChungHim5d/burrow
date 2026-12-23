package main

import "Burrow/internal/setupfiles"

// setupDownloadsDir asks Windows for the user's Downloads folder.
func setupDownloadsDirReal() (string, error) { return setupfiles.KnownFolderDownloads() }
