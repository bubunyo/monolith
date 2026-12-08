package vm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	mnet "github.com/bubunyo/monolith/net"
)

const configFileName = "config.json"

// VMConfig holds the per-VM hardware configuration.
type VMConfig struct {
	CPUs          uint   `json:"cpus"`
	Memory        uint64 `json:"memory"`                   // bytes
	NetworkMode   string `json:"network_mode"`             // "nat", "shared", "host", "isolated", "none"
	NetworkName   string `json:"network_name,omitempty"`   // named network to join (for shared/isolated modes)
	HostInterface string `json:"host_interface,omitempty"` // physical NIC for "host" mode (e.g. "en0")
	Image         string `json:"image,omitempty"`          // base image: "kata", "alpine", "docker", "container" or "cluster"
	Engine        string `json:"engine,omitempty"`         // docker image only: "docker" (default) or "containerd"
	Kubernetes    bool   `json:"kubernetes,omitempty"`     // obsolete: docker hosts used to run k3s; read only so 'docker start' can clear it
	K3sVersion    string `json:"k3s_version,omitempty"`    // cluster image: k3s release, e.g. "v1.36.5+k3s1" (default DefaultK3sVersion)
	KubePort      int    `json:"kube_port,omitempty"`      // cluster image: host port on 127.0.0.1 forwarded to the k3s API
	GuestLayout   int    `json:"guest_layout,omitempty"`   // docker and alpine images: GuestLayout its disk was created with
	Rosetta       bool   `json:"rosetta,omitempty"`        // docker and cluster images: run x86-64 binaries with Rosetta
	DataDiskSize  int64  `json:"data_disk_size,omitempty"` // docker image only: data disk bytes (--disk; default DefaultDataDiskSize)

	// ClusterAddons is the cluster image's addon state by name; addons not
	// in it have their catalog default.
	ClusterAddons map[string]AddonConfig `json:"cluster_addons,omitempty"`

	// Sandbox makes a docker image VM a repo sandbox (`monolith sandbox`).
	Sandbox *SandboxConfig `json:"sandbox,omitempty"`
	// Container makes the VM a container (`monolith container`).
	Container *ContainerConfig `json:"container,omitempty"`
	MAC       string           `json:"mac,omitempty"` // assigned on first boot, then reused
}

// DefaultConfig returns the default VM configuration: 1 vCPU, 512 MiB RAM,
// NAT networking, Alpine base image.
func DefaultConfig() VMConfig {
	return VMConfig{
		CPUs:        1,
		Memory:      512 * 1024 * 1024,
		NetworkMode: mnet.NetworkNAT,
		Image:       DefaultImage,
	}
}

// ReadConfig reads the VM configuration from its config file.
// If the file does not exist, default values are returned, except that a VM
// directory that already holds an Alpine disk.img stays on Alpine.
func ReadConfig(name string) (VMConfig, error) {
	dir, err := VMDir(name)
	if err != nil {
		return DefaultConfig(), nil
	}

	data, err := os.ReadFile(filepath.Join(dir, configFileName))
	if err != nil {
		if os.IsNotExist(err) {
			cfg := DefaultConfig()
			if _, err := os.Stat(filepath.Join(dir, alpineDiskName)); err == nil {
				cfg.Image = ImageAlpine
			}
			return cfg, nil
		}
		return VMConfig{}, fmt.Errorf("reading config: %w", err)
	}

	var cfg VMConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), nil
	}

	// Guard against zero values from corrupt or hand-edited files.
	if cfg.CPUs == 0 {
		cfg.CPUs = 1
	}
	if cfg.Memory == 0 {
		cfg.Memory = 512 * 1024 * 1024
	}
	if cfg.NetworkMode == "" {
		cfg.NetworkMode = mnet.NetworkNAT
	}
	// Configs written before base images existed belong to Alpine VMs with
	// a persistent disk; keep booting them as Alpine.
	if cfg.Image == "" {
		cfg.Image = ImageAlpine
	}

	return cfg, nil
}

// WriteConfig persists the VM configuration to its config file.
func WriteConfig(name string, cfg VMConfig) error {
	dir, err := VMDir(name)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating VM directory: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}

	return os.WriteFile(filepath.Join(dir, configFileName), data, 0644)
}
