package config

import (
	"errors"
	"fmt"
	"sync"

	"github.com/zalando/go-keyring"
)

const keyringService = "makostudio-cli"

// ErrSecretNotFound means no token is stored under that key.
var ErrSecretNotFound = errors.New("secret not found")

// SecretStore keeps access tokens. The real one is the system keychain.
type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// Keychain stores secrets in the system keychain.
type Keychain struct{}

// Get returns the secret under key, or ErrSecretNotFound.
func (Keychain) Get(key string) (string, error) {
	value, err := keyring.Get(keyringService, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrSecretNotFound
	}
	if err != nil {
		return "", fmt.Errorf("mako needs a working system keychain to keep your login, but couldn't read it: %w", err)
	}
	return value, nil
}

// Set stores value under key.
func (Keychain) Set(key, value string) error {
	if err := keyring.Set(keyringService, key, value); err != nil {
		return fmt.Errorf("mako needs a working system keychain to keep your login, but couldn't save to it: %w", err)
	}
	return nil
}

// Delete removes key. A missing key is not an error.
func (Keychain) Delete(key string) error {
	if err := keyring.Delete(keyringService, key); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("removing from the system keychain: %w", err)
	}
	return nil
}

// MemorySecrets is a SecretStore for tests.
type MemorySecrets struct {
	mu     sync.Mutex
	values map[string]string
}

// Get returns the secret under key, or ErrSecretNotFound.
func (m *MemorySecrets) Get(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return value, nil
}

// Set stores value under key.
func (m *MemorySecrets) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]string{}
	}
	m.values[key] = value
	return nil
}

// Delete removes key.
func (m *MemorySecrets) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, key)
	return nil
}
