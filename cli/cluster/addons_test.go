package cluster

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bubunyo/monolith/vm"
)

func writeAddonCluster(t *testing.T, name string, layout int) {
	t.Helper()
	cfg := vm.DefaultConfig()
	cfg.Image = vm.ImageCluster
	cfg.GuestLayout = layout
	require.NoError(t, vm.WriteConfig(name, cfg))
	old := flagName
	flagName = name
	t.Cleanup(func() { flagName = old })
}

func TestSetAddonOnStoppedClusterIsPending(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeAddonCluster(t, "c", vm.GuestLayout)
	require.NoError(t, vm.WriteAppliedAddons("c", vm.VMConfig{}))

	require.NoError(t, setAddon("metrics-server", false, nil))
	cfg, err := vm.ReadConfig("c")
	require.NoError(t, err)
	a, _ := vm.LookupAddon("metrics-server")
	require.False(t, vm.AddonEnabled(cfg, a))
	require.Equal(t, "disabled (pending)", addonStatus(cfg, a, vm.AppliedAddons("c")))

	require.NoError(t, setAddon("metrics-server", true, nil))
	cfg, _ = vm.ReadConfig("c")
	require.Equal(t, "enabled", addonStatus(cfg, a, vm.AppliedAddons("c")))
}

func TestSetAddonRefusals(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeAddonCluster(t, "old", vm.GuestLayoutImageLoad)
	require.ErrorContains(t, setAddon("metrics-server", false, nil), "before addon support")

	writeAddonCluster(t, "paused", vm.GuestLayout)
	require.NoError(t, vm.WriteState("paused", os.Getpid(), "", vm.StatusPaused))
	require.ErrorContains(t, setAddon("metrics-server", false, nil), "resume it first")

	writeAddonCluster(t, "c", vm.GuestLayout)
	require.ErrorContains(t, setAddon("no-such-addon", true, nil), "no addon")
	require.ErrorContains(t, setAddon("metrics-server", true, map[string]string{"x": "1"}), "no option")
}

func TestParseSet(t *testing.T) {
	opts, err := parseSet([]string{"port=5001", "alias=a=b"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"port": "5001", "alias": "a=b"}, opts)
	_, err = parseSet([]string{"port"})
	require.Error(t, err)
}

func TestStartConfigAddons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := startConfig(startCommand(t, "new-cluster", "--addons", "storage-provisioner"))
	require.NoError(t, err)
	a, _ := vm.LookupAddon("local-path")
	require.True(t, cfg.ClusterAddons["local-path"].Enabled, "aliases resolve to the addon")
	require.True(t, vm.AddonEnabled(cfg, a))

	_, err = startConfig(startCommand(t, "new-cluster", "--addons", "nope"))
	require.ErrorContains(t, err, "no addon")
}

func TestSetAddonTraefikOptions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeAddonCluster(t, "c", vm.GuestLayout)

	require.NoError(t, setAddon("ingress", true, map[string]string{"http": "8088", "https": "8443"}))
	cfg, err := vm.ReadConfig("c")
	require.NoError(t, err)
	a, _ := vm.LookupAddon("traefik")
	require.True(t, vm.AddonEnabled(cfg, a))
	require.Equal(t, map[string]int{"http": 8088, "https": 8443}, a.Ports(cfg))

	require.NoError(t, setAddon("traefik", true, map[string]string{"http": "9000"}))
	cfg, _ = vm.ReadConfig("c")
	require.Equal(t, map[string]int{"http": 9000, "https": 8443}, a.Ports(cfg), "options are kept and updated")

	require.ErrorContains(t, setAddon("traefik", true, map[string]string{"https": "9000"}), "both port 9000")
	require.ErrorContains(t, setAddon("traefik", true, map[string]string{"dashboard": "yes please"}), "isn't true or false")
}

func TestSetAddonNeedsItsLayout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	writeAddonCluster(t, "c", vm.GuestLayoutAddons)
	require.ErrorContains(t, setAddon("registry", true, nil), "recreate it")
	require.ErrorContains(t, setAddon("traefik", true, nil), "recreate it")
	require.NoError(t, setAddon("metrics-server", false, nil), "addons without manifests still work")
	require.NoError(t, setAddon("traefik", false, nil), "disabling is always allowed")

	cfg, _ := vm.ReadConfig("c")
	require.ErrorContains(t, enableAddons(&cfg, []string{"registry"}), "recreate it")
}
