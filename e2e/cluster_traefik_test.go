//go:build e2e

package e2e

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestClusterTraefik enables the Traefik addon on free high ports, routes an
// Ingress by host to nginx from the Mac, moves the http port with --set, and
// disables it again.
func TestClusterTraefik(t *testing.T) {
	requireTool(t, "kubectl")
	const name = "e2e-traefik"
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
	mustKubectl := func(args ...string) {
		t.Helper()
		out, code := kubectl(args...)
		require.Zero(t, code, out)
	}
	t.Cleanup(func() { run(t, env, binary, "cluster", "rm", "--force", "--name", name) })

	cluster("start")
	mustKubectl("create", "deployment", "web", "--image=nginx:alpine")
	mustKubectl("expose", "deployment", "web", "--port=80")
	mustKubectl("rollout", "status", "deployment/web", "--timeout=5m")

	http1, https := freePort(t), freePort(t)
	out := cluster("addons", "enable", "ingress", "--set", "http="+strconv.Itoa(http1), "--set", "https="+strconv.Itoa(https))
	require.Contains(t, out, fmt.Sprintf("http://app.localhost:%d", http1), "enable says where it answers")
	_, code := kubectl("-n", "kube-system", "get", "deployment", "traefik")
	require.Zero(t, code, "enable waits for traefik")
	class, _ := kubectl("get", "ingressclass", "traefik", "-o", `jsonpath={.metadata.annotations.ingressclass\.kubernetes\.io/is-default-class}`)
	require.Equal(t, "true", class)

	mustKubectl("create", "ingress", "web", "--rule=web.localhost/*=web:80")
	waitServesHost(t, http1, "web.localhost", "Welcome to nginx", 3*time.Minute)
	require.False(t, servesHost(http1, "other.localhost", "Welcome to nginx"), "only the Ingress's host is routed")

	http2 := freePort(t)
	out = cluster("addons", "enable", "traefik", "--set", "http="+strconv.Itoa(http2))
	require.Contains(t, out, "traefik updated")
	waitServesHost(t, http2, "web.localhost", "Welcome to nginx", 3*time.Minute)
	require.Eventually(t, func() bool { return !servesHost(http1, "web.localhost", "nginx") }, time.Minute, time.Second,
		"the old port stops answering")

	// A boot finds the manifest already in place; the sync must still pass.
	cluster("stop")
	cluster("start")
	waitServesHost(t, http2, "web.localhost", "Welcome to nginx", 3*time.Minute)

	cluster("addons", "disable", "traefik")
	_, code = kubectl("-n", "kube-system", "get", "deployment", "traefik")
	require.NotZero(t, code, "disable waits until traefik is gone")
	_, code = kubectl("get", "ingressclass", "traefik")
	require.NotZero(t, code)
	require.Eventually(t, func() bool { return !servesHost(http2, "web.localhost", "nginx") }, time.Minute, time.Second)
}

// servesHost reports whether localhost:port answers 200 with want in the
// body for a request with Host host.
func servesHost(port int, host, want string) bool {
	req, err := http.NewRequest("GET", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	if err != nil {
		return false
	}
	req.Host = host
	// A fresh connection each time: a kept-alive one outlives the forward.
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode == http.StatusOK && strings.Contains(string(body), want)
}

func waitServesHost(t *testing.T, port int, host, want string, timeout time.Duration) {
	t.Helper()
	require.Eventually(t, func() bool { return servesHost(port, host, want) }, timeout, time.Second,
		"localhost:%d never served %q for %s", port, want, host)
}
