//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/stretchr/testify/require"
)

// TestClusterRegistry enables the registry addon on a free port with an
// alias, pushes an image to localhost from the test, runs pods from it
// under both names, checks it survives a restart, and disables it.
func TestClusterRegistry(t *testing.T) {
	requireTool(t, "kubectl")
	const clusterName = "e2e-registry"
	env := []string{"KUBECONFIG=" + filepath.Join(t.TempDir(), "config")}
	cluster := func(args ...string) string {
		t.Helper()
		return must(t, env, binary, append([]string{"cluster"}, append(args, "--name", clusterName)...)...)
	}
	kubectl := func(args ...string) (string, int) {
		t.Helper()
		out, code := run(t, env, "kubectl", append([]string{"--context", "cluster-" + clusterName}, args...)...)
		return strings.TrimSpace(out), code
	}
	t.Cleanup(func() { run(t, env, binary, "cluster", "rm", "--force", "--name", clusterName) })

	port := freePort(t)
	cluster("start")
	out := cluster("addons", "enable", "registry", "--set", "port="+strconv.Itoa(port), "--set", "aliases=registry.e2e")
	require.Contains(t, out, fmt.Sprintf("localhost:%d/NAME:TAG", port))
	require.Eventually(t, func() bool { return registryAnswers(port) }, time.Minute, time.Second, "localhost:%d/v2/ never answered", port)

	// Push the arm64 busybox to the cluster's registry from the Mac.
	src, err := name.ParseReference("busybox:1.37")
	require.NoError(t, err)
	img, err := remote.Image(src, remote.WithPlatform(v1.Platform{OS: "linux", Architecture: "arm64"}))
	require.NoError(t, err)
	dst, err := name.ParseReference(fmt.Sprintf("localhost:%d/e2e/busybox:1", port), name.Insecure)
	require.NoError(t, err)
	require.NoError(t, remote.Write(dst, img))

	runPod := func(pod, image string) {
		t.Helper()
		out, code := kubectl("run", pod, "--image="+image, "--image-pull-policy=Always", "--restart=Never", "--command", "--", "echo", "registry-ok")
		require.Zero(t, code, out)
		out, code = kubectl("wait", "--for=jsonpath={.status.phase}=Succeeded", "pod/"+pod, "--timeout=3m")
		require.Zero(t, code, "pod %s from %s: %s", pod, image, out)
		logs, _ := kubectl("logs", pod)
		require.Equal(t, "registry-ok", logs)
	}
	runPod("by-localhost", fmt.Sprintf("localhost:%d/e2e/busybox:1", port))
	runPod("by-alias", "registry.e2e/e2e/busybox:1")

	cluster("stop")
	cluster("start")
	runPod("after-restart", fmt.Sprintf("localhost:%d/e2e/busybox:1", port))

	cluster("addons", "disable", "registry", "--force")
	require.Eventually(t, func() bool {
		_, code := kubectl("get", "namespace", "monolith-registry")
		return code != 0
	}, 3*time.Minute, 2*time.Second, "the registry's namespace stays")
	require.Eventually(t, func() bool { return !registryAnswers(port) }, time.Minute, time.Second)
}

func registryAnswers(port int) bool {
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/v2/", port))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
