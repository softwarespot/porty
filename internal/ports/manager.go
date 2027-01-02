package ports

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/softwarespot/porty/internal/helpers"
)

type mode string

const (
	modeInit mode = "init"
	modeLoad mode = "load"
)

type Manager struct {
	ports    *Ports
	path     string
	fileLock *helpers.Flock
	mu       sync.RWMutex
	closed   bool
}

func Init(path string) error {
	m, err := newManager(path, modeInit)
	if err != nil {
		return err
	}
	return m.Close()
}

func Load(path string) (*Manager, error) {
	return newManager(path, modeLoad)
}

func newManager(path string, mode mode) (*Manager, error) {
	m := &Manager{
		ports:    New(),
		path:     path,
		fileLock: helpers.NewFlock(path + ".lock"),
	}

	if err := m.fileLock.Lock(true, 1*time.Second); err != nil {
		if errors.Is(err, helpers.ErrFlockTimeout) {
			return nil, fmt.Errorf("ports database %q is currently in use. Retry again", m.path)
		}
		return nil, fmt.Errorf("unable to lock the ports database %q: %w", m.path, err)
	}

	switch mode {
	case modeInit:
		if err := ensureFileDoesNotExist(m.path); err != nil {
			return nil, m.closeWithError(err)
		}
		if err := atomicWriteAsJSON(m.path, m.ports); err != nil {
			return nil, fmt.Errorf("unable to write to the ports database %q: %w", m.path, m.closeWithError(err))
		}
	case modeLoad:
		f, err := os.OpenFile(m.path, os.O_RDONLY, 0)
		if err != nil {
			return nil, fmt.Errorf("unable open/read the ports database %q: %w", m.path, m.closeWithError(err))
		}
		if err := json.NewDecoder(f).Decode(&m.ports); err != nil {
			if closeErr := f.Close(); closeErr != nil {
				err = fmt.Errorf("%w: unable to close the ports database %q: %w", err, m.path, closeErr)
			}
			return nil, fmt.Errorf("unable to read the ports database %q: %w", m.path, m.closeWithError(err))
		}
		if err := f.Close(); err != nil {
			return nil, fmt.Errorf("unable to close the ports database %q: %w", m.path, m.closeWithError(err))
		}
	}
	return m, nil
}

func ensureFileDoesNotExist(path string) error {
	if _, err := os.Lstat(path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("unable to check the ports database %q: %w", path, err)
		}
		return nil
	}
	return fmt.Errorf("ports database %q already exists: %w", path, os.ErrExist)
}

func (m *Manager) closeWithError(err error) error {
	if closeErr := m.Close(); closeErr != nil {
		return fmt.Errorf("%w: %w", err, closeErr)
	}
	return err
}

func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil
	}

	if err := m.fileLock.Unlock(); err != nil {
		return fmt.Errorf("unable to unlock the ports database %q: %w", m.path, err)
	}
	m.closed = true

	return nil
}

func (m *Manager) All(sortBy SortBy) []UserPort {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return nil
	}

	return m.ports.All(sortBy)
}

func (m *Manager) AllByUsername(username string, sortBy SortBy) ([]UserPort, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return nil, fmt.Errorf("ports database %q is closed", m.path)
	}

	return m.ports.AllByUsername(username, sortBy)
}

func (m *Manager) Register(username, appName string) (UserPort, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return UserPort{}, fmt.Errorf("ports database %q is closed", m.path)
	}

	prevUserPorts := slices.Clone(m.ports.UserPorts)
	up, err := m.ports.Register(username, appName)
	if err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}

	if err := atomicWriteAsJSON(m.path, m.ports); err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}
	return up, nil
}

func (m *Manager) Unregister(username, appName string) (UserPort, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return UserPort{}, fmt.Errorf("ports database %q is closed", m.path)
	}

	prevUserPorts := slices.Clone(m.ports.UserPorts)
	up, err := m.ports.Unregister(username, appName)
	if err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}

	if err := atomicWriteAsJSON(m.path, m.ports); err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}
	return up, nil
}

func (m *Manager) Get(username, appName string) (UserPort, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return UserPort{}, fmt.Errorf("ports database %q is closed", m.path)
	}

	prevUserPorts := slices.Clone(m.ports.UserPorts)
	up, err := m.ports.Get(username, appName)
	if err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}

	if err := atomicWriteAsJSON(m.path, m.ports); err != nil {
		m.ports.UserPorts = prevUserPorts
		return UserPort{}, err
	}
	return up, nil
}

func (m *Manager) GetByPort(port Port) (UserPort, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return UserPort{}, fmt.Errorf("ports database %q is closed", m.path)
	}

	return m.ports.GetByPort(port)
}

func (m *Manager) Next() (Port, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return 0, fmt.Errorf("ports database %q is closed", m.path)
	}

	return m.ports.Next()
}

type Info struct {
	Path    string
	MinPort Port
	MaxPort Port
}

func (m *Manager) Info() Info {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return Info{}
	}

	return Info{
		Path:    m.path,
		MinPort: m.ports.MinPort,
		MaxPort: m.ports.MaxPort,
	}
}

func (m *Manager) ToPort(s string) (Port, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return 0, fmt.Errorf("ports database %q is closed", m.path)
	}

	return m.ports.ToPort(s)
}

func (m *Manager) ToSortBy(s string) (SortBy, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if m.closed {
		return SortByUsernameAppName, fmt.Errorf("ports database %q is closed", m.path)
	}

	return m.ports.ToSortBy(s)
}

func atomicWriteAsJSON(path string, v any) error {
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("unable to stat the ports database %q: %w", path, err)
	}

	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("unable to create a temporary ports database for %q: %w", path, err)
	}

	if err := json.NewEncoder(f).Encode(v); err != nil {
		return cleanupTempFileWithError(f, err)
	}

	if info != nil {
		if err := f.Chmod(info.Mode().Perm()); err != nil {
			err = fmt.Errorf("unable to set permissions on temporary ports database %q: %w", f.Name(), err)
			return cleanupTempFileWithError(f, err)
		}
	}

	if err := f.Sync(); err != nil {
		return cleanupTempFileWithError(f, err)
	}
	if err := f.Close(); err != nil {
		err = fmt.Errorf("unable to write temporary ports database %q: %w", f.Name(), err)
		return removeTempFileWithError(f.Name(), err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		err = fmt.Errorf("unable to replace the ports database %q: %w", path, err)
		return removeTempFileWithError(f.Name(), err)
	}
	return nil
}

func cleanupTempFileWithError(f *os.File, err error) error {
	if closeErr := f.Close(); closeErr != nil {
		err = fmt.Errorf("%w: %w", closeErr, err)
	}
	path := f.Name()
	return removeTempFileWithError(path, err)
}

func removeTempFileWithError(path string, err error) error {
	if removeErr := os.Remove(path); removeErr != nil {
		err = fmt.Errorf("%w: unable to remove temporary ports database %q: %w", removeErr, path, err)
	}
	return err
}
