//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// The setup wizard's entry (project.nsi: UNINST_KEY_NAME "Ghostman", HKCU only).
const uninstallKeyPath = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Ghostman`

type registryUninstallEntry struct{}

func platformUninstallEntry() uninstallEntry { return registryUninstallEntry{} }

func (registryUninstallEntry) Values() (uninstallValues, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKeyPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return uninstallValues{}, false, nil
	}
	if err != nil {
		return uninstallValues{}, false, err
	}
	defer k.Close()
	str := func(name string) string {
		s, _, err := k.GetStringValue(name)
		if err != nil {
			return ""
		}
		return s
	}
	return uninstallValues{
		InstallLocation: str("InstallLocation"),
		UninstallString: str("UninstallString"),
		DisplayVersion:  str("DisplayVersion"),
	}, true, nil
}

// SetDisplayVersion writes into the EXISTING key only (never creates one).
func (registryUninstallEntry) SetDisplayVersion(version string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue("DisplayVersion", version)
}
