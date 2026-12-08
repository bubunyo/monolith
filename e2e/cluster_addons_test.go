//go:build e2e

package e2e

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClusterAddons toggles a k3s-bundled addon (metrics-server) through
// `monolith cluster addons`: on a running cluster (k3s restarts, pods carry
// on), and on a stopped one (saved as pending, applied by start).
func TestClusterAddons(t *testing.T) {
	requireTool(t, "kubectl")
	const name = "e2e-addons"
	env := []string{"KUBECONFIG=" + filepath.Join(t.TempDir(), "config")}
	cluster := func(args ...string) string {
		t.Helper()
		return must(t, env, binary, append([]string{"cluster"}, append(args, "--name", name)...)...)
	}
	kubectl := func(args ...string) (string, int) {
		t.Helper()
		out, code := run(t, env, "kubectl", append([]string{"--context", "cluster-" + name}, args...)...)
		return strings.TrimSpace(out), code
	}
	status := func(addon string) string {
		t.Helper()
		m := regexp.MustCompile(`(?m)^` + addon + `\s+(\S+(?: \(pending\))?)`).FindStringSubmatch(cluster("addons", "list"))
		require.NotNil(t, m, "%s not listed", addon)
		return m[1]
	}
	metricsServerExists := func() bool {
		_, code := kubectl("-n", "kube-system", "get", "deployment", "metrics-server")
		return code == 0
	}
	topWorks := func() bool {
		_, code := kubectl("top", "node")
		return code == 0
	}
	t.Cleanup(func() { run(t, env, binary, "cluster", "rm", "--force", "--name", name) })

	cluster("start", "--addons", "storage-provisioner")
	require.Equal(t, "enabled", status("metrics-server"))
	require.Equal(t, "enabled", status("local-path"))
	require.Eventually(t, topWorks, 3*time.Minute, 2*time.Second, "kubectl top node never worked")

	must(t, env, "kubectl", "--context", "cluster-"+name, "create", "deployment", "keep", "--image=nginx:alpine")
	must(t, env, "kubectl", "--context", "cluster-"+name, "rollout", "status", "deployment/keep", "--timeout=5m")
	pod := func() string {
		out, code := kubectl("get", "pod", "-l", "app=keep", "-o", "jsonpath={.items[0].metadata.uid}")
		require.Zero(t, code, out)
		return out
	}
	before := pod()

	cluster("addons", "disable", "metrics-server")
	require.Equal(t, "disabled", status("metrics-server"))
	require.False(t, metricsServerExists(), "disable waits until it's gone")
	_, code := kubectl("get", "apiservice", "v1beta1.metrics.k8s.io")
	require.NotZero(t, code, "the metrics APIService went with it")
	require.Equal(t, before, pod(), "the pod carried on across the k3s restart")

	cluster("addons", "enable", "metrics-server")
	require.True(t, metricsServerExists())
	require.Eventually(t, topWorks, 3*time.Minute, 2*time.Second, "kubectl top node didn't come back")

	// Stopped: saved, pending until start applies it.
	cluster("stop")
	cluster("addons", "disable", "metrics-server")
	require.Equal(t, "disabled (pending)", status("metrics-server"))
	cluster("start")
	require.Equal(t, "disabled", status("metrics-server"))
	require.False(t, metricsServerExists())

	cluster("stop")
	cluster("addons", "enable", "metrics-server")
	require.Equal(t, "enabled (pending)", status("metrics-server"))
	cluster("start")
	require.Equal(t, "enabled", status("metrics-server"))
	require.True(t, metricsServerExists())
}
