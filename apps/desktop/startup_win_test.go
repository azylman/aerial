package main

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRegistryStore struct {
	values    map[string]string
	setErr    error
	deleteErr error
}

func newFakeRegistryStore() *fakeRegistryStore {
	return &fakeRegistryStore{values: make(map[string]string)}
}

func (f *fakeRegistryStore) SetStringValue(name, value string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.values[name] = value
	return nil
}

func (f *fakeRegistryStore) DeleteValue(name string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if _, ok := f.values[name]; !ok {
		return os.ErrNotExist
	}
	delete(f.values, name)
	return nil
}

func TestWindowsStartupManager_EnableAndDisable(t *testing.T) {
	t.Parallel()

	store := newFakeRegistryStore()
	mgr := NewWindowsStartupManager(store, `C:\Users\Alice\AppData\Local\Aerial\Aerial.exe`)

	require.NoError(t, mgr.SetEnabled(true))
	assert.Equal(t, `"C:\Users\Alice\AppData\Local\Aerial\Aerial.exe"`, store.values["Aerial"])

	require.NoError(t, mgr.SetEnabled(false))
	_, exists := store.values["Aerial"]
	assert.False(t, exists)

	// Disabling again when already absent is a no-op.
	require.NoError(t, mgr.SetEnabled(false))
}

func TestWindowsStartupManager_AlreadyQuotedPath(t *testing.T) {
	t.Parallel()

	store := newFakeRegistryStore()
	mgr := NewWindowsStartupManager(store, `"C:\Program Files\Aerial\Aerial.exe"`)

	require.NoError(t, mgr.SetEnabled(true))
	assert.Equal(t, `"C:\Program Files\Aerial\Aerial.exe"`, store.values["Aerial"])
}

func TestWindowsStartupManager_ResolvesExecutableWhenEmpty(t *testing.T) {
	t.Parallel()

	store := newFakeRegistryStore()
	mgr := NewWindowsStartupManager(store, "")
	mgr.exeFn = func() (string, error) {
		return `C:\Aerial\Aerial.exe`, nil
	}

	require.NoError(t, mgr.SetEnabled(true))
	assert.Equal(t, `"C:\Aerial\Aerial.exe"`, store.values["Aerial"])
}

func TestWindowsStartupManager_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("nil store", func(t *testing.T) {
		t.Parallel()
		mgr := NewWindowsStartupManager(nil, `C:\Aerial\Aerial.exe`)
		assert.Error(t, mgr.SetEnabled(true))
		assert.Error(t, mgr.SetEnabled(false))
	})

	t.Run("executable resolution error", func(t *testing.T) {
		t.Parallel()
		store := newFakeRegistryStore()
		mgr := NewWindowsStartupManager(store, "")
		mgr.exeFn = func() (string, error) {
			return "", errors.New("boom")
		}
		assert.Error(t, mgr.SetEnabled(true))
	})

	t.Run("empty resolved executable", func(t *testing.T) {
		t.Parallel()
		store := newFakeRegistryStore()
		mgr := NewWindowsStartupManager(store, "")
		mgr.exeFn = func() (string, error) {
			return "   ", nil
		}
		assert.Error(t, mgr.SetEnabled(true))
	})

	t.Run("store set error", func(t *testing.T) {
		t.Parallel()
		store := newFakeRegistryStore()
		store.setErr = errors.New("access denied")
		mgr := NewWindowsStartupManager(store, `C:\Aerial\Aerial.exe`)
		assert.Error(t, mgr.SetEnabled(true))
	})

	t.Run("store delete error", func(t *testing.T) {
		t.Parallel()
		store := newFakeRegistryStore()
		store.deleteErr = errors.New("access denied")
		mgr := NewWindowsStartupManager(store, `C:\Aerial\Aerial.exe`)
		assert.Error(t, mgr.SetEnabled(false))
	})
}
