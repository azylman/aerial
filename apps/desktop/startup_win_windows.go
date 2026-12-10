//go:build windows

package main

import (
	"errors"
	"os"

	"github.com/samber/oops"
	"golang.org/x/sys/windows/registry"
)

type hkcuRunRegistryStore struct {
	keyPath string
}

func newHKCURunRegistryStore() *hkcuRunRegistryStore {
	return &hkcuRunRegistryStore{keyPath: windowsRunKeyPath}
}

func (s *hkcuRunRegistryStore) SetStringValue(name, value string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, s.keyPath, registry.SET_VALUE)
	if err != nil {
		return oops.In(errDomain).With("key_path", s.keyPath).Wrapf(err, "open HKCU Run registry key")
	}
	defer func() { _ = key.Close() }()
	if err := key.SetStringValue(name, value); err != nil {
		return oops.In(errDomain).With("key_path", s.keyPath).With("value_name", name).Wrapf(err, "write HKCU Run registry value")
	}
	return nil
}

func (s *hkcuRunRegistryStore) DeleteValue(name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, s.keyPath, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return os.ErrNotExist
		}
		return oops.In(errDomain).With("key_path", s.keyPath).Wrapf(err, "open HKCU Run registry key for delete")
	}
	defer func() { _ = key.Close() }()
	if err := key.DeleteValue(name); err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return os.ErrNotExist
		}
		return oops.In(errDomain).With("key_path", s.keyPath).With("value_name", name).Wrapf(err, "delete HKCU Run registry value")
	}
	return nil
}
