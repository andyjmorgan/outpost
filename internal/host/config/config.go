// Package config is the agent's local state under ~/.config/outpost-host, or
// %LOCALAPPDATA%\outpost-host on Windows (OUTPOST_CONFIG_DIR overrides): device.json (the
// enrolment, no secrets), the refresh token (OS keychain, Windows Credential Manager, or
// credentials.json 0600), and status.json (what the running daemon is doing, for
// `outpost-host status`).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/zalando/go-keyring"
)

// Defaults baked into the binary; flags and OUTPOST_ISSUER / OUTPOST_CONTROL_PLANE override them.
const (
	DefaultIssuer       = "https://auth.agentoutpost.app/realms/outpost"
	DefaultControlPlane = "https://dash.agentoutpost.app"
	// LegacyControlPlane is the control plane's earlier address. It still routes to the same
	// service, so machines enrolled against it keep working.
	LegacyControlPlane = "https://outpost.andrewmorgan.ai"
	DefaultClientID    = "outpost-host"
	// DefaultWebClientID is the OAuth client browsers sign in with. A browser proves it belongs
	// to this machine's owner with an identity token issued to that client.
	DefaultWebClientID = "outpost"
	DefaultScope       = "openid profile email offline_access"
	keyringService     = "outpost-host"
)

// Dir returns the state directory.
func Dir() (string, error) {
	if d := os.Getenv("OUTPOST_CONFIG_DIR"); d != "" {
		return d, nil
	}
	if runtime.GOOS == "windows" {
		// %LOCALAPPDATA%, not the roaming %APPDATA%: the state is this machine's (its device id,
		// its key, its sessions) and must not follow the user to another computer.
		base, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "outpost-host"), nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "outpost-host"), nil
}

// Device is the local enrolment.
type Device struct {
	DeviceID        string    `json:"deviceId"`
	Name            string    `json:"name,omitempty"`
	Issuer          string    `json:"issuer"`
	ControlPlane    string    `json:"controlPlane"`
	ClientID        string    `json:"clientId"`
	CredentialStore string    `json:"credentialStore"`
	EnrolledAt      time.Time `json:"enrolledAt"`
	// Registered: the control plane accepted POST /api/v1/devices/enrol.
	Registered bool `json:"registered"`
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(append(data, '\n'))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ErrNotEnrolled means there is no device.json.
var ErrNotEnrolled = errors.New("this machine is not enrolled: run `outpost-host enrol`")

// LoadDevice reads device.json.
func LoadDevice(dir string) (*Device, error) {
	data, err := os.ReadFile(filepath.Join(dir, "device.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotEnrolled
	}
	if err != nil {
		return nil, err
	}
	var d Device
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("device.json: %w", err)
	}
	return &d, nil
}

// SaveDevice writes device.json (0600).
func SaveDevice(dir string, d *Device) error { return writeJSON(filepath.Join(dir, "device.json"), d) }

// Status is what the daemon reports about itself.
type Status struct {
	PID         int       `json:"pid"`
	State       string    `json:"state"`
	Since       time.Time `json:"since"`
	URL         string    `json:"url"`
	LastError   string    `json:"lastError,omitempty"`
	Connects    int       `json:"connects"`
	Version     string    `json:"version"`
	ConnectedAt time.Time `json:"connectedAt,omitzero"`
	// ClientSocket is where a client on this computer (the desktop app) reaches the running
	// agent, and HostKey the public key, in hex, the agent answers a channel with. Both are
	// empty when the agent is not listening there.
	ClientSocket string `json:"clientSocket,omitempty"`
	HostKey      string `json:"hostKey,omitempty"`
}

// SaveStatus writes status.json.
func SaveStatus(dir string, s Status) error { return writeJSON(filepath.Join(dir, "status.json"), s) }

// LoadStatus reads status.json.
func LoadStatus(dir string) (*Status, error) {
	data, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if err != nil {
		return nil, err
	}
	var s Status
	return &s, json.Unmarshal(data, &s)
}

// Store keeps the refresh token.
type Store interface {
	Kind() string
	Get() (string, error)
	Set(token string) error
	Delete() error
}

// ErrNoToken means the store holds no refresh token.
var ErrNoToken = errors.New("no refresh token stored: run `outpost-host enrol`")

// OpenStore returns the store of kind "keychain" or "file" for a device.
func OpenStore(dir, kind, deviceID string) (Store, error) {
	switch kind {
	case "keychain":
		return &keychainStore{user: deviceID}, nil
	case "file", "":
		return &fileStore{path: filepath.Join(dir, "credentials.json")}, nil
	}
	return nil, fmt.Errorf("unknown credential store %q (keychain or file)", kind)
}

// ChooseStore returns the keychain when it works here (a write and read-back succeed), else the
// file. "keychain" and "file" force one.
func ChooseStore(dir, want, deviceID string) (Store, error) {
	if want == "file" {
		return OpenStore(dir, "file", deviceID)
	}
	k := &keychainStore{user: deviceID}
	err := probeKeychain(deviceID)
	if err == nil {
		return k, nil
	}
	if want == "keychain" {
		return nil, fmt.Errorf("keychain unavailable: %w", err)
	}
	return OpenStore(dir, "file", deviceID)
}

// probeKeychain writes, reads back and deletes a probe entry, within 5 s (a locked keyring can
// prompt and wait). On Linux without a session bus there is no Secret Service to ask.
func probeKeychain(deviceID string) error {
	if runtime.GOOS == "linux" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return errors.New("no D-Bus session bus (Secret Service unreachable)")
	}
	done := make(chan error, 1)
	go func() {
		probe := "probe-" + deviceID
		err := keyring.Set(keyringService, probe, "ok")
		if err == nil {
			var got string
			got, err = keyring.Get(keyringService, probe)
			_ = keyring.Delete(keyringService, probe)
			if err == nil && got != "ok" {
				err = errors.New("keychain read-back mismatch")
			}
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		return errors.New("keychain did not answer within 5 s")
	}
}

// The keyring library adds a new secret on every Set and leaves the previous one. The agent
// rotates its refresh token, so several copies pile up, and one Delete removes only one of them.
// Unenrol has to remove every copy: whichever one is left still signs the machine in.
var (
	keychainSet    = keyring.Set
	keychainGet    = keyring.Get
	keychainDelete = keyring.Delete
)

type keychainStore struct{ user string }

func (k *keychainStore) Kind() string { return "keychain" }
func (k *keychainStore) Get() (string, error) {
	v, err := keychainGet(keyringService, k.user)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoToken
	}
	return v, err
}
func (k *keychainStore) Set(token string) error {
	if err := k.Delete(); err != nil {
		return err
	}
	return keychainSet(keyringService, k.user, token)
}
func (k *keychainStore) Delete() error {
	for range 256 {
		err := keychainDelete(keyringService, k.user)
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	_, err := keychainGet(keyringService, k.user)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("the keychain still has a refresh token")
}

type fileStore struct{ path string }

type credentials struct {
	RefreshToken string `json:"refreshToken"`
}

func (f *fileStore) Kind() string { return "file" }
func (f *fileStore) Get() (string, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", err
	}
	var c credentials
	if err := json.Unmarshal(data, &c); err != nil {
		return "", fmt.Errorf("credentials.json: %w", err)
	}
	if c.RefreshToken == "" {
		return "", ErrNoToken
	}
	return c.RefreshToken, nil
}
func (f *fileStore) Set(token string) error {
	return writeJSON(f.path, credentials{RefreshToken: token})
}
func (f *fileStore) Delete() error {
	err := os.Remove(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
