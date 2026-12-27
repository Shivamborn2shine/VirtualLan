package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TrustedPeer represents a paired device that can auto-connect/transfer.
type TrustedPeer struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	AddedAt  string `json:"addedAt"`
}

// Config holds persistent application configuration.
type Config struct {
	DeviceID          string                 `json:"deviceId"`
	DeviceName        string                 `json:"deviceName"`
	SaveDir           string                 `json:"saveDir"`
	DefaultLanes      int                    `json:"defaultLanes"`
	ChunkSizeMB       int                    `json:"chunkSizeMB"`
	AutoAcceptTrusted bool                   `json:"autoAcceptTrusted"`
	GuestModeEnabled  bool                   `json:"guestModeEnabled"`
	TrustedPeers      map[string]TrustedPeer `json:"trustedPeers"`
}

// UpdatePatch holds optional fields to update in Config.
type UpdatePatch struct {
	DeviceName        *string `json:"deviceName,omitempty"`
	SaveDir           *string `json:"saveDir,omitempty"`
	DefaultLanes      *int    `json:"defaultLanes,omitempty"`
	ChunkSizeMB       *int    `json:"chunkSizeMB,omitempty"`
	AutoAcceptTrusted *bool   `json:"autoAcceptTrusted,omitempty"`
	GuestModeEnabled  *bool   `json:"guestModeEnabled,omitempty"`
}

// Store provides thread-safe access to persistent configuration.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// DefaultConfigDir returns %APPDATA%\VLan (or fallback ~/.vlan).
func DefaultConfigDir() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "VLan")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".vlan"
	}
	return filepath.Join(home, ".vlan")
}

// DefaultSaveDir returns %USERPROFILE%\Downloads\VLan.
func DefaultSaveDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", "VLanDownloads")
	}
	return filepath.Join(home, "Downloads", "VLan")
}

func randomDeviceID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("vlan-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

// Open loads config from configDir/config.json or initializes defaults.
func Open(configDir, nameOverride, saveDirOverride string) (*Store, error) {
	if configDir == "" {
		configDir = DefaultConfigDir()
	}
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	cfgPath := filepath.Join(configDir, "config.json")

	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "Windows-Laptop"
	}

	cfg := Config{
		DeviceID:          randomDeviceID(),
		DeviceName:        host,
		SaveDir:           DefaultSaveDir(),
		DefaultLanes:      8,
		ChunkSizeMB:       4,
		AutoAcceptTrusted: true,
		GuestModeEnabled:  true,
		TrustedPeers:      make(map[string]TrustedPeer),
	}

	dirty := false
	data, err := os.ReadFile(cfgPath)
	if err == nil {
		if jerr := json.Unmarshal(data, &cfg); jerr != nil {
			dirty = true
		}
	} else {
		dirty = true
	}

	if cfg.DeviceID == "" {
		cfg.DeviceID = randomDeviceID()
		dirty = true
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = host
		dirty = true
	}
	if cfg.SaveDir == "" {
		cfg.SaveDir = DefaultSaveDir()
		dirty = true
	}
	if cfg.TrustedPeers == nil {
		cfg.TrustedPeers = make(map[string]TrustedPeer)
		dirty = true
	}
	cfg.DefaultLanes = clampInt(cfg.DefaultLanes, 2, 16)
	cfg.ChunkSizeMB = clampInt(cfg.ChunkSizeMB, 1, 16)

	if nameOverride != "" {
		cfg.DeviceName = nameOverride
	}
	if saveDirOverride != "" {
		cfg.SaveDir = saveDirOverride
	}

	if err := os.MkdirAll(cfg.SaveDir, 0o755); err != nil {
		return nil, fmt.Errorf("create save dir: %w", err)
	}

	s := &Store{
		path: cfgPath,
		cfg:  cfg,
	}
	if dirty {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Get returns a deep copy of the current configuration.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.TrustedPeers = make(map[string]TrustedPeer, len(s.cfg.TrustedPeers))
	for k, v := range s.cfg.TrustedPeers {
		cp.TrustedPeers[k] = v
	}
	return cp
}

// Update applies partial updates and persists to disk.
func (s *Store) Update(patch UpdatePatch) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if patch.DeviceName != nil && *patch.DeviceName != "" {
		s.cfg.DeviceName = *patch.DeviceName
	}
	if patch.SaveDir != nil && *patch.SaveDir != "" {
		cleaned := filepath.Clean(*patch.SaveDir)
		if err := os.MkdirAll(cleaned, 0o755); err != nil {
			return Config{}, fmt.Errorf("invalid save dir: %w", err)
		}
		s.cfg.SaveDir = cleaned
	}
	if patch.DefaultLanes != nil {
		s.cfg.DefaultLanes = clampInt(*patch.DefaultLanes, 2, 16)
	}
	if patch.ChunkSizeMB != nil {
		s.cfg.ChunkSizeMB = clampInt(*patch.ChunkSizeMB, 1, 16)
	}
	if patch.AutoAcceptTrusted != nil {
		s.cfg.AutoAcceptTrusted = *patch.AutoAcceptTrusted
	}
	if patch.GuestModeEnabled != nil {
		s.cfg.GuestModeEnabled = *patch.GuestModeEnabled
	}

	if err := s.saveLocked(); err != nil {
		return Config{}, err
	}

	cp := s.cfg
	cp.TrustedPeers = make(map[string]TrustedPeer, len(s.cfg.TrustedPeers))
	for k, v := range s.cfg.TrustedPeers {
		cp.TrustedPeers[k] = v
	}
	return cp, nil
}

// SetTrusted adds or removes a peer from TrustedPeers and persists.
func (s *Store) SetTrusted(deviceID, name string, trusted bool) error {
	if deviceID == "" {
		return fmt.Errorf("empty deviceID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cfg.TrustedPeers == nil {
		s.cfg.TrustedPeers = make(map[string]TrustedPeer)
	}
	if trusted {
		if name == "" {
			name = deviceID
		}
		s.cfg.TrustedPeers[deviceID] = TrustedPeer{
			DeviceID: deviceID,
			Name:     name,
			AddedAt:  time.Now().Format(time.RFC3339),
		}
	} else {
		delete(s.cfg.TrustedPeers, deviceID)
	}
	return s.saveLocked()
}

// IsTrusted checks if a peer is trusted.
func (s *Store) IsTrusted(deviceID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.cfg.TrustedPeers[deviceID]
	return ok
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
