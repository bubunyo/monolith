package vm

import (
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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
		require.LessOrEqual(t, a.MinLayout, GuestLayout, "addon %s: new clusters must be able to run it", a.Name)
		if a.hasManifest || a.Kind == AddonKindManifest || a.Kind == AddonKindChart {
			require.GreaterOrEqual(t, a.MinLayout, GuestLayoutAddonManifests, "addon %s has manifests", a.Name)
		}
		require.NotEmpty(t, a.Maintainer, a.Name)
		switch a.Kind {
		case AddonKindK3s:
			require.NotEmpty(t, a.K3s, a.Name)
			if a.hasManifest {
				data, err := renderAddonManifest(sub, a, addonOptions(VMConfig{}, a))
				require.NoError(t, err, a.Name)
				requireYAML(t, data)
			}
		case AddonKindManifest, AddonKindChart:
			data, err := renderAddonManifest(sub, a, addonOptions(VMConfig{}, a))
			require.NoError(t, err, a.Name)
			requireYAML(t, data)
			for _, m := range regexp.MustCompile(`(?m)^\s*image:\s*(\S+)`).FindAllStringSubmatch(string(data), -1) {
				require.Contains(t, a.Images, m[1], "addon %s: the manifest's images are listed (and pinned) in addon.yaml", a.Name)
			}
		case AddonKindDaemon:
		default:
			t.Fatalf("addon %s: unknown kind %q", a.Name, a.Kind)
		}
		defaults := map[string]string{}
		for k, o := range a.Options {
			require.Contains(t, []string{"", OptionPort, OptionBool, OptionString, OptionHosts, OptionSize}, o.Type, "addon %s option %s", a.Name, k)
			defaults[k] = o.Default
		}
		_, err := checkOptions(VMConfig{}, a, defaults)
		require.NoError(t, err, "addon %s: defaults must be valid", a.Name)
		_, err = a.RenderNote(VMConfig{})
		require.NoError(t, err, "addon %s: note", a.Name)
		if a.hasMirrors {
			mirrors := map[string]any{}
			require.NoError(t, addMirrors(sub, a, addonOptions(VMConfig{}, a), mirrors), a.Name)
			require.NotEmpty(t, mirrors, a.Name)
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
	"metrics/addon.yaml":       {Data: []byte("name: metrics\ndescription: m\nmaintainer: k\nkind: k3s\nk3s: metrics-server\ndefault: true\n")},
	"web/addon.yaml":           {Data: []byte("name: web\ndescription: w\nmaintainer: x\nkind: manifest\nrequires: [base]\noptions:\n  port: {default: \"80\", type: port}\n  tls: {default: \"443\", type: port}\n  debug: {default: \"false\", type: bool}\n")},
	"web/manifest.yaml.tmpl":   {Data: []byte("kind: Service\nport: {{.Options.port}}\ndebug: {{.Options.debug}}\n")},
	"base/addon.yaml":          {Data: []byte("name: base\ndescription: b\nmaintainer: x\nkind: chart\nnamespace: base-ns\naliases: [foundation]\n")},
	"base/chart.tgz":           {Data: []byte("chart-bytes")},
	"base/values.yaml.tmpl":    {Data: []byte("replicas: 1\n")},
	"proxy/addon.yaml":         {Data: []byte("name: proxy\ndescription: p\nmaintainer: k\nkind: k3s\nk3s: traefik\naliases: [ingress]\n")},
	"proxy/manifest.yaml.tmpl": {Data: []byte("kind: HelmChartConfig\n")},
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
	require.Empty(t, r.manifests, "addons that are off render nothing")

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
	require.Equal(t, "kind: Service\nport: 8080\ndebug: false\n", string(r.manifests["web.yaml"]))
	require.NotContains(t, r.manifests, "metrics.yaml", "a k3s addon without a template has no manifest")

	proxy, err := LookupAddon("ingress")
	require.NoError(t, err)
	_, err = SetAddon(&cfg, proxy, true, nil)
	require.NoError(t, err)
	r, err = renderAddons(testCatalogFS, addons, cfg)
	require.NoError(t, err)
	require.NotContains(t, string(r.k3sConfig), "traefik", "enabled: no longer disabled")
	require.Equal(t, "kind: HelmChartConfig\n", string(r.manifests["proxy.yaml"]), "and configured by its template")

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
	_, err = SetAddon(&cfg, web, true, map[string]string{"port": "http"})
	require.ErrorContains(t, err, "isn't a port")
	_, err = SetAddon(&cfg, web, true, map[string]string{"port": "70000"})
	require.ErrorContains(t, err, "isn't a port")
	_, err = SetAddon(&cfg, web, true, map[string]string{"port": "443"})
	require.ErrorContains(t, err, "both port 443")
	_, err = SetAddon(&cfg, web, true, map[string]string{"debug": "maybe"})
	require.ErrorContains(t, err, "isn't true or false")
	_, err = SetAddon(&cfg, web, true, map[string]string{"debug": "1", "port": "08080"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"debug": "true", "port": "8080"}, cfg.ClusterAddons["web"].Options, "normalized")
	require.Equal(t, map[string]int{"port": 8080, "tls": 443}, web.Ports(cfg))
	_, err = SetAddon(&cfg, web, true, map[string]string{"tls": "8080"})
	require.ErrorContains(t, err, "both port 8080", "checked against the saved options too")
	cfg = VMConfig{}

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
	require.Equal(t, map[string]bool{"metrics": true, "web": false, "base": false, "proxy": false}, AppliedAddons("c"))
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

func TestTraefikAddon(t *testing.T) {
	sub, err := fs.Sub(embeddings, addonsRoot)
	require.NoError(t, err)
	r, err := renderAddons(sub, catalog, VMConfig{})
	require.NoError(t, err)
	require.Contains(t, string(r.k3sConfig), "- traefik\n", "off by default")
	require.Empty(t, r.manifests)

	cfg := VMConfig{}
	a, err := LookupAddon("ingress")
	require.NoError(t, err)
	require.Equal(t, "traefik", a.Name)
	_, err = SetAddon(&cfg, a, true, map[string]string{"http": "8088"})
	require.NoError(t, err)
	r, err = renderAddons(sub, catalog, cfg)
	require.NoError(t, err)
	require.NotContains(t, string(r.k3sConfig), "traefik")

	var hcc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			ValuesContent string `yaml:"valuesContent"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal(r.manifests["traefik.yaml"], &hcc))
	require.Equal(t, "HelmChartConfig", hcc.Kind)
	require.Equal(t, "traefik", hcc.Metadata.Name, "the name k3s's HelmChart looks for")
	var values struct {
		Ports map[string]struct {
			ExposedPort int `yaml:"exposedPort"`
		} `yaml:"ports"`
		IngressRoute struct {
			Dashboard struct {
				Enabled bool `yaml:"enabled"`
			} `yaml:"dashboard"`
		} `yaml:"ingressRoute"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(hcc.Spec.ValuesContent), &values))
	require.Equal(t, 8088, values.Ports["web"].ExposedPort)
	require.Equal(t, 443, values.Ports["websecure"].ExposedPort)
	require.False(t, values.IngressRoute.Dashboard.Enabled)
	require.Equal(t, map[string]int{"http": 8088, "https": 443}, a.Ports(cfg))

	note, err := a.RenderNote(cfg)
	require.NoError(t, err)
	require.Equal(t, "Traefik serves http://localhost:8088 and https://localhost (self-signed certificate). An Ingress with host app.localhost answers on http://app.localhost:8088.", note)
}

func TestRegistryAddon(t *testing.T) {
	sub, err := fs.Sub(embeddings, addonsRoot)
	require.NoError(t, err)
	r, err := renderAddons(sub, catalog, VMConfig{})
	require.NoError(t, err)
	require.Nil(t, r.registries, "no mirrors while no addon has them")
	require.NotContains(t, string(r.k3sConfig), "private-registry")

	cfg := VMConfig{}
	a, err := LookupAddon("registry")
	require.NoError(t, err)
	localPath, _ := LookupAddon("local-path")
	_, err = SetAddon(&cfg, localPath, false, nil)
	require.NoError(t, err)
	changed, err := SetAddon(&cfg, a, true, map[string]string{"port": "5001", "aliases": "Registry.Local, reg.test:5000,"})
	require.NoError(t, err)
	require.Equal(t, []string{"local-path", "registry"}, changed, "it requires local-path")
	require.Equal(t, "registry.local,reg.test:5000", cfg.ClusterAddons["registry"].Options["aliases"], "normalized")

	r, err = renderAddons(sub, catalog, cfg)
	require.NoError(t, err)
	var reg struct {
		Mirrors map[string]struct {
			Endpoint []string `yaml:"endpoint"`
		} `yaml:"mirrors"`
	}
	require.NoError(t, yaml.Unmarshal(r.registries, &reg))
	want := []string{"http://10.43.0.50:5001"}
	require.Len(t, reg.Mirrors, 3)
	for _, name := range []string{"localhost:5001", "registry.local", "reg.test:5000"} {
		require.Equal(t, want, reg.Mirrors[name].Endpoint, name)
	}
	require.Contains(t, string(r.k3sConfig), "private-registry: /opt/monolith/addons/registries.yaml")
	require.Contains(t, string(r.manifests["registry.yaml"]), "clusterIP: 10.43.0.50")
	require.Contains(t, string(r.manifests["registry.yaml"]), "port: 5001")

	// Another alias changes registries.yaml, and so k3s.yaml (k3s restarts).
	before := string(r.k3sConfig)
	_, err = SetAddon(&cfg, a, true, map[string]string{"aliases": "registry.local"})
	require.NoError(t, err)
	r, err = renderAddons(sub, catalog, cfg)
	require.NoError(t, err)
	require.NotEqual(t, before, string(r.k3sConfig))

	_, err = SetAddon(&cfg, a, true, map[string]string{"aliases": "bad host"})
	require.ErrorContains(t, err, "isn't a host name")
	_, err = SetAddon(&cfg, a, true, map[string]string{"size": "10GB"})
	require.ErrorContains(t, err, "isn't a size")

	note, err := a.RenderNote(cfg)
	require.NoError(t, err)
	require.Contains(t, note, "localhost:5001/NAME:TAG")
	require.Contains(t, note, "or under registry.local")
}

func TestWriteAddonsShareRegistries(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "registries.yaml")
	require.NoError(t, writeAddonsShare(dir, renderedAddons{k3sConfig: []byte("a\n"), registries: []byte("mirrors: {}\n")}))
	require.FileExists(t, reg)
	require.NoError(t, writeAddonsShare(dir, renderedAddons{k3sConfig: []byte("b\n")}))
	require.NoFileExists(t, reg, "removed with the last mirror")
}

func TestAddMirrorsConflict(t *testing.T) {
	fsys := fstest.MapFS{
		"a/registries.yaml.tmpl": {Data: []byte("mirrors:\n  \"x\": {endpoint: [\"http://1\"]}\n")},
		"b/registries.yaml.tmpl": {Data: []byte("mirrors:\n  \"x\": {endpoint: [\"http://2\"]}\n")},
	}
	mirrors := map[string]any{}
	require.NoError(t, addMirrors(fsys, Addon{Name: "a", dir: "a"}, nil, mirrors))
	require.ErrorContains(t, addMirrors(fsys, Addon{Name: "b", dir: "b"}, nil, mirrors), "set by another addon")
}
