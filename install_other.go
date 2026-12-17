//go:build !windows

package main

// No installer outside Windows: neither installed nor portable, no registry.
func platformUninstallEntry() uninstallEntry { return nil }
