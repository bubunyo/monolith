package vm

import (
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// The embedded catalog is valid: unique names and aliases, known kinds,
// pinned images, requirements that exist and don't loop, and templates
// that render with their defaults.
func TestAddonCatalog(t *testing.T) {
	require.NotEmpty(t, Addons())
	sub, err := fs.Sub(embeddings, addonsRoot)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, a := range Addons() {
		for _, n := range append([]string{a.Name}, a.Aliases...) {
			require.False(t, seen[n], "name or alias %q used twice", n)
			seen[n] = true
		}
		require.NotEmpty(t, a.Description, a.Name)
		require.NotEmpty(t, a.Maintainer, a.Name)
		switch a.Kind {
		case AddonKindK3s:
			require.NotEmpty(t, a.K3s, a.Name)
		case AddonKindManifest, AddonKindChart:
			data, err := renderAddonManifest(sub, a, addonOptions(VMConfig{}, a))
			require.NoError(t, err, a.Name)
			requireYAML(t, data)
		case AddonKindDaemon:
		default:
			t.Fatalf("addon %s: unknown kind %q", a.Name, a.Kind)
		}
		for _, img := range a.Images {
			require.Contains(t, img, "@sha256:", "addon %s: image %s must be pinned by digest", a.Name, img)
		}
		for _, w := range a.Wait {
			require.Regexp(t, `^[a-z0-9-]+/[a-z0-9-]+$`, w.Deployment, a.Name)
		}
		requireNoCycle(t, a, nil)
	}
}

func requireNoCycle(t *testing.T, a Addon, path []string) {
	t.Helper()
	require.NotContains(t, path, a.Name, "requires loop: %v", append(path, a.Name))
	for _, r := range a.Requires {
		dep, err := LookupAddon(r)
		require.NoError(t, err, "addon %s requires %s", a.Name, r)
		requireNoCycle(t, dep, append(path, a.Name))
	}
}

func requireYAML(t *testing.T, data []byte) {
	t.Helper()
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	for {
		var doc any
		err := dec.Decode(&doc)
		if err != nil {
			require.Equal(t, "EOF", err.Error())
			return
		}
	}
}

var testCatalogFS = fstest.MapFS{
	"metrics/addon.yaml":     {Data: []byte("name: metrics\ndescription: m\nmaintainer: k\nkind: k3s\nk3s: metrics-server\ndefault: true\n")},
	"web/addon.yaml":         {Data: []byte("name: web\ndescription: w\nmaintainer: x\nkind: manifest\nrequires: [base]\noptions:\n  port: \"80\"\n")},
	"web/manifest.yaml.tmpl": {Data: []byte("kind: Service\nport: {{.Options.port}}\n")},
	"base/addon.yaml":        {Data: []byte("name: base\ndescription: b\nmaintainer: x\nkind: chart\nnamespace: base-ns\naliases: [foundation]\n")},
	"base/chart.tgz":         {Data: []byte("chart-bytes")},
	"base/values.yaml.tmpl":  {Data: []byte("replicas: 1\n")},
}

func useTestCatalog(t *testing.T) []Addon {
	t.Helper()
	addons, err := loadCatalog(testCatalogFS)
	require.NoError(t, err)
	old := catalog
	catalog = addons
	t.Cleanup(func() { catalog = old })
	return addons
}

func TestRenderAddons(t *testing.T) {
	addons := useTestCatalog(t)

	r, err := renderAddons(testCatalogFS, addons, VMConfig{})
	require.NoError(t, err)
	require.Equal(t, "# Written by monolith from config.json; edits are overwritten.\ndisable:\n    - traefik\n", string(r.k3sConfig))
	require.Empty(t, r.manifests, "manifest and chart addons are off by default")

	cfg := VMConfig{}
	web, err := LookupAddon("web")
	require.NoError(t, err)
	changed, err := SetAddon(&cfg, web, true, map[string]string{"port": "8080"})
	require.NoError(t, err)
	require.Equal(t, []string{"base", "web"}, changed, "enabling web enables what it requires")
	metrics, err := LookupAddon("metrics")
	require.NoError(t, err)
	_, err = SetAddon(&cfg, metrics, false, nil)
	require.NoError(t, err)

	r, err = renderAddons(testCatalogFS, addons, cfg)
	require.NoError(t, err)
	require.Contains(t, string(r.k3sConfig), "- metrics-server\n    - traefik\n")
	require.Equal(t, "kind: Service\nport: 8080\n", string(r.manifests["web.yaml"]))

	var hc struct {
		Kind string `yaml:"kind"`
		Spec struct {
			ChartContent    string `yaml:"chartContent"`
			TargetNamespace string `yaml:"targetNamespace"`
			ValuesContent   string `yaml:"valuesContent"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal(r.manifests["base.yaml"], &hc))
	require.Equal(t, "HelmChart", hc.Kind)
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("chart-bytes")), hc.Spec.ChartContent)
	require.Equal(t, "base-ns", hc.Spec.TargetNamespace)
	require.Equal(t, "replicas: 1\n", hc.Spec.ValuesContent)
}

func TestSetAddonRules(t *testing.T) {
	useTestCatalog(t)
	cfg := VMConfig{}
	web, _ := LookupAddon("web")
	base, err := LookupAddon("foundation")
	require.NoError(t, err, "aliases resolve")
	require.Equal(t, "base", base.Name)

	_, err = SetAddon(&cfg, web, true, map[string]string{"nope": "1"})
	require.ErrorContains(t, err, `no option "nope"`)

	_, err = SetAddon(&cfg, web, true, nil)
	require.NoError(t, err)
	_, err = SetAddon(&cfg, base, false, nil)
	require.ErrorContains(t, err, "web requires base")

	changed, err := SetAddon(&cfg, web, true, nil)
	require.NoError(t, err)
	require.Empty(t, changed, "already enabled")

	_, err = LookupAddon("missing")
	require.Error(t, err)
}

func TestWriteAddonsShare(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, writeAddonsShare(dir, renderedAddons{
		k3sConfig: []byte("disable: []\n"),
		manifests: map[string][]byte{"a.yaml": []byte("a"), "b.yaml": []byte("b")},
	}))
	require.NoError(t, writeAddonsShare(dir, renderedAddons{
		k3sConfig: []byte("disable: [x]\n"),
		manifests: map[string][]byte{"b.yaml": []byte("b2")},
	}))
	got, err := os.ReadFile(filepath.Join(dir, "k3s.yaml"))
	require.NoError(t, err)
	require.Equal(t, "disable: [x]\n", string(got))
	entries, err := os.ReadDir(filepath.Join(dir, "manifests"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "a.yaml is gone")
	got, err = os.ReadFile(filepath.Join(dir, "manifests", "b.yaml"))
	require.NoError(t, err)
	require.Equal(t, "b2", string(got))
}

func TestAppliedAddons(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	useTestCatalog(t)
	require.Nil(t, AppliedAddons("c"))
	require.NoError(t, os.MkdirAll(filepath.Join(os.Getenv("HOME"), ".monolith", "vms", "c"), 0755))
	require.NoError(t, WriteAppliedAddons("c", VMConfig{}))
	require.Equal(t, map[string]bool{"metrics": true, "web": false, "base": false}, AppliedAddons("c"))
}

func TestParseAddonsReply(t *testing.T) {
	require.NoError(t, parseAddonsReply("ok\n"))
	require.ErrorContains(t, parseAddonsReply("error removing an addon: boom\n"), "boom")
	require.ErrorContains(t, parseAddonsReply(""), "still be starting")
	require.ErrorContains(t, parseAddonsReply("what"), "unexpected")
}

func TestClusterAddonsShareByGuestLayout(t *testing.T) {
	require.False(t, AddonsSupported(VMConfig{GuestLayout: GuestLayoutImageLoad}))
	require.True(t, AddonsSupported(VMConfig{GuestLayout: GuestLayout}))
}
