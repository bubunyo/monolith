package vm

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/bubunyo/monolith"
)

// Cluster addons (`monolith cluster addons`). The catalog is embedded under
// embeddings/cluster/addons/<name>/. The host renders the enabled set into
// the VM's addons share; cluster-setup installs it before k3s starts, and
// cluster-addons (guest port ClusterAddonsPort) applies changes while it runs.
const (
	// ClusterAddonsPort is the guest's addon sync service (cluster-serve
	// addons), reached through the daemon's addons.sock.
	ClusterAddonsPort = 2383

	addonsShareTag = "addons"
	addonsRoot     = "embeddings/cluster/addons"

	AddonKindK3s      = "k3s"      // a component k3s packages; toggled through its disable list, optionally configured by manifest.yaml.tmpl
	AddonKindManifest = "manifest" // manifest.yaml.tmpl
	AddonKindChart    = "chart"    // chart.tgz + values.yaml.tmpl, installed by k3s's helm-controller
	AddonKindDaemon   = "daemon"   // host side only
)

// Addon is one catalog entry (addon.yaml).
type Addon struct {
	Name        string                 `yaml:"name"`
	Description string                 `yaml:"description"`
	Maintainer  string                 `yaml:"maintainer"`
	Kind        string                 `yaml:"kind"`
	K3s         string                 `yaml:"k3s,omitempty"`       // kind k3s: the component's name in k3s's --disable
	Default     bool                   `yaml:"default,omitempty"`   // enabled unless the user disables it
	Version     string                 `yaml:"version,omitempty"`   // shown by `addons list`; k3s addons show the k3s version
	Namespace   string                 `yaml:"namespace,omitempty"` // kind chart: target namespace
	Aliases     []string               `yaml:"aliases,omitempty"`
	Images      []string               `yaml:"images,omitempty"` // pinned by digest, multi-arch with linux/arm64
	Requires    []string               `yaml:"requires,omitempty"`
	Options     map[string]AddonOption `yaml:"options,omitempty"` // for --set
	Confirm     string                 `yaml:"confirm,omitempty"` // asked before disabling
	Wait        []AddonWait            `yaml:"wait,omitempty"`
	Note        string                 `yaml:"note,omitempty"`       // template printed after enabling
	MinLayout   int                    `yaml:"min_layout,omitempty"` // guest layout the addon needs, beyond GuestLayoutAddons

	dir         string // catalog directory, for templates and charts
	hasManifest bool   // kind k3s: manifest.yaml.tmpl configures the component
	hasMirrors  bool   // registries.yaml.tmpl: registry mirrors for the node's containerd
}

// AddonOption is a --set option with its default.
type AddonOption struct {
	Default string `yaml:"default"`
	Type    string `yaml:"type,omitempty"` // port, bool or string (default)
}

// Option types.
const (
	OptionPort   = "port"
	OptionBool   = "bool"
	OptionString = "string"
	OptionHosts  = "hosts" // comma-separated host names, maybe empty
	OptionSize   = "size"  // a Kubernetes quantity like 10Gi
)

var (
	hostRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	sizeRE = regexp.MustCompile(`^[1-9][0-9]*(Mi|Gi|Ti)$`)
)

// addonsSharePath is the addons share in the guest; k3s reads the
// registries file from it.
const addonsSharePath = "/opt/monolith/addons"

// splitList splits a comma-separated option, dropping empty entries.
func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// templateFuncs are available in addon templates.
var templateFuncs = template.FuncMap{"list": splitList}

// RenderNote renders the addon's note with its options. The template has
// url: {{url "http" .Options.http "app"}} is http://app.localhost:<port>,
// leaving out the scheme's default port.
func (a Addon) RenderNote(cfg VMConfig) (string, error) {
	if a.Note == "" {
		return "", nil
	}
	funcs := template.FuncMap{"url": func(scheme, port string, host ...string) string {
		h := "localhost"
		if len(host) > 0 {
			h = host[0] + ".localhost"
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			return scheme + "://" + h
		}
		return scheme + "://" + h + ":" + port
	}}
	tmpl, err := template.New(a.Name).Funcs(funcs).Option("missingkey=error").Parse(a.Note)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, struct{ Options map[string]string }{addonOptions(cfg, a)}); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

// Ports returns the addon's options of type port, by name.
func (a Addon) Ports(cfg VMConfig) map[string]int {
	ports := map[string]int{}
	for k, v := range addonOptions(cfg, a) {
		if a.Options[k].Type == OptionPort {
			ports[k], _ = strconv.Atoi(v)
		}
	}
	return ports
}

// AddonWait is an object whose readiness shows the addon is up, and whose
// absence shows it is gone.
type AddonWait struct {
	Deployment string `yaml:"deployment,omitempty"` // namespace/name
}

// AddonConfig is an addon's saved state in config.json.
type AddonConfig struct {
	Enabled bool              `json:"enabled"`
	Options map[string]string `json:"options,omitempty"`
}

var catalog []Addon

func init() {
	sub, err := fs.Sub(embeddings, addonsRoot)
	if err != nil {
		panic(err)
	}
	if catalog, err = loadCatalog(sub); err != nil {
		panic(err)
	}
}

// loadCatalog reads every <name>/addon.yaml in fsys.
func loadCatalog(fsys fs.FS) ([]Addon, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var addons []Addon
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := fs.ReadFile(fsys, path.Join(e.Name(), "addon.yaml"))
		if err != nil {
			return nil, err
		}
		var a Addon
		if err := yaml.Unmarshal(data, &a); err != nil {
			return nil, fmt.Errorf("addon %s: %w", e.Name(), err)
		}
		if a.Name != e.Name() {
			return nil, fmt.Errorf("addon %s: name is %q", e.Name(), a.Name)
		}
		a.dir = e.Name()
		if a.Kind == AddonKindK3s {
			_, err := fs.Stat(fsys, path.Join(e.Name(), "manifest.yaml.tmpl"))
			a.hasManifest = err == nil
		}
		_, err = fs.Stat(fsys, path.Join(e.Name(), "registries.yaml.tmpl"))
		a.hasMirrors = err == nil
		addons = append(addons, a)
	}
	sort.Slice(addons, func(i, j int) bool { return addons[i].Name < addons[j].Name })
	return addons, nil
}

// Addons returns the catalog, sorted by name.
func Addons() []Addon { return catalog }

// LookupAddon finds an addon by name or alias.
func LookupAddon(name string) (Addon, error) {
	for _, a := range catalog {
		if a.Name == name {
			return a, nil
		}
		for _, alias := range a.Aliases {
			if alias == name {
				return a, nil
			}
		}
	}
	return Addon{}, fmt.Errorf("no addon %q; see 'monolith cluster addons list'", name)
}

// AddonEnabled reports whether a is enabled in cfg.
func AddonEnabled(cfg VMConfig, a Addon) bool {
	if c, ok := cfg.ClusterAddons[a.Name]; ok {
		return c.Enabled
	}
	return a.Default
}

// AddonsSupported reports whether the cluster's disk has the addon pieces.
func AddonsSupported(cfg VMConfig) bool {
	return cfg.GuestLayout >= GuestLayoutAddons
}

// AddonSupported reports whether the cluster's disk can run addon a.
func AddonSupported(cfg VMConfig, a Addon) bool {
	return AddonsSupported(cfg) && cfg.GuestLayout >= a.MinLayout
}

// SetAddon enables or disables a (and, when enabling, what it requires) in
// cfg with the given --set options, and returns the addons it changed.
func SetAddon(cfg *VMConfig, a Addon, enable bool, opts map[string]string) ([]string, error) {
	opts, err := checkOptions(*cfg, a, opts)
	if err != nil {
		return nil, err
	}
	if !enable {
		for _, other := range catalog {
			if other.Name != a.Name && AddonEnabled(*cfg, other) && contains(other.Requires, a.Name) {
				return nil, fmt.Errorf("%s requires %s; disable %s first", other.Name, a.Name, other.Name)
			}
		}
	}
	if cfg.ClusterAddons == nil {
		cfg.ClusterAddons = map[string]AddonConfig{}
	}
	var changed []string
	var set func(a Addon, opts map[string]string) error
	set = func(a Addon, opts map[string]string) error {
		if enable {
			for _, r := range a.Requires {
				dep, err := LookupAddon(r)
				if err != nil {
					return err
				}
				if !AddonEnabled(*cfg, dep) {
					if err := set(dep, nil); err != nil {
						return err
					}
				}
			}
		}
		c := cfg.ClusterAddons[a.Name]
		before := AddonEnabled(*cfg, a)
		c.Enabled = enable
		for k, v := range opts {
			if c.Options == nil {
				c.Options = map[string]string{}
			}
			c.Options[k] = v
		}
		cfg.ClusterAddons[a.Name] = c
		if before != enable || len(opts) > 0 {
			changed = append(changed, a.Name)
		}
		return nil
	}
	return changed, set(a, opts)
}

// checkOptions validates --set options against their types, normalizing
// bools, and checks that the addon's ports stay distinct.
func checkOptions(cfg VMConfig, a Addon, opts map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range opts {
		o, ok := a.Options[k]
		if !ok {
			return nil, fmt.Errorf("addon %s has no option %q", a.Name, k)
		}
		switch o.Type {
		case OptionPort:
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 65535 {
				return nil, fmt.Errorf("addon %s: %s=%q isn't a port (1-65535)", a.Name, k, v)
			}
			v = strconv.Itoa(n)
		case OptionBool:
			b, err := strconv.ParseBool(v)
			if err != nil {
				return nil, fmt.Errorf("addon %s: %s=%q isn't true or false", a.Name, k, v)
			}
			v = strconv.FormatBool(b)
		case OptionHosts:
			hosts := splitList(strings.ToLower(v))
			for _, h := range hosts {
				if !hostRE.MatchString(h) {
					return nil, fmt.Errorf("addon %s: %s: %q isn't a host name", a.Name, k, h)
				}
			}
			v = strings.Join(hosts, ",")
		case OptionSize:
			if !sizeRE.MatchString(v) {
				return nil, fmt.Errorf("addon %s: %s=%q isn't a size like 10Gi", a.Name, k, v)
			}
		}
		out[k] = v
	}
	merged := addonOptions(cfg, a)
	for k, v := range out {
		merged[k] = v
	}
	seen := map[string]string{}
	for _, k := range sortedKeys(merged) {
		if a.Options[k].Type != OptionPort {
			continue
		}
		if other, ok := seen[merged[k]]; ok {
			return nil, fmt.Errorf("addon %s: %s and %s are both port %s", a.Name, other, k, merged[k])
		}
		seen[merged[k]] = k
	}
	return out, nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// addonOptions merges an addon's defaults with the saved options.
func addonOptions(cfg VMConfig, a Addon) map[string]string {
	opts := map[string]string{}
	for k, o := range a.Options {
		opts[k] = o.Default
	}
	for k, v := range cfg.ClusterAddons[a.Name].Options {
		opts[k] = v
	}
	return opts
}

// renderedAddons is what the addons share holds.
type renderedAddons struct {
	k3sConfig  []byte
	registries []byte            // nil when no addon has mirrors
	manifests  map[string][]byte // file name -> content
}

// renderAddons renders cfg's enabled addons from the catalog in fsys.
func renderAddons(fsys fs.FS, addons []Addon, cfg VMConfig) (renderedAddons, error) {
	out := renderedAddons{manifests: map[string][]byte{}}
	disable := []string{}
	mirrors := map[string]any{}
	for _, a := range addons {
		enabled := AddonEnabled(cfg, a)
		if enabled && a.hasMirrors {
			if err := addMirrors(fsys, a, addonOptions(cfg, a), mirrors); err != nil {
				return out, fmt.Errorf("addon %s: %w", a.Name, err)
			}
		}
		switch a.Kind {
		case AddonKindK3s:
			if !enabled {
				disable = append(disable, a.K3s)
				continue
			}
			if !a.hasManifest {
				continue
			}
			fallthrough
		case AddonKindManifest, AddonKindChart:
			if !enabled {
				continue
			}
			data, err := renderAddonManifest(fsys, a, addonOptions(cfg, a))
			if err != nil {
				return out, fmt.Errorf("addon %s: %w", a.Name, err)
			}
			out.manifests[a.Name+".yaml"] = data
		}
	}
	sort.Strings(disable)
	k3sCfg := map[string]any{"disable": disable}
	header := "# Written by monolith from config.json; edits are overwritten.\n"
	if len(mirrors) > 0 {
		reg, err := yaml.Marshal(map[string]any{"mirrors": mirrors})
		if err != nil {
			return out, err
		}
		out.registries = append([]byte(header), reg...)
		k3sCfg["private-registry"] = addonsSharePath + "/registries.yaml"
		// k3s reads the file only at startup: a change to it must change
		// this file too, which restarts k3s.
		sum := sha256.Sum256(out.registries)
		header += "# registries.yaml sha256 " + hex.EncodeToString(sum[:8]) + "\n"
	}
	k3s, err := yaml.Marshal(k3sCfg)
	if err != nil {
		return out, err
	}
	out.k3sConfig = append([]byte(header), k3s...)
	return out, nil
}

// addMirrors renders a's registries.yaml.tmpl and adds its mirrors.
func addMirrors(fsys fs.FS, a Addon, opts map[string]string, mirrors map[string]any) error {
	data, err := renderTemplate(fsys, path.Join(a.dir, "registries.yaml.tmpl"), struct{ Options map[string]string }{opts})
	if err != nil {
		return err
	}
	var frag struct {
		Mirrors map[string]any `yaml:"mirrors"`
	}
	if err := yaml.Unmarshal(data, &frag); err != nil {
		return fmt.Errorf("registries.yaml.tmpl: %w", err)
	}
	for name, m := range frag.Mirrors {
		if _, ok := mirrors[name]; ok {
			return fmt.Errorf("mirror %q is set by another addon", name)
		}
		mirrors[name] = m
	}
	return nil
}

// renderAddonManifest renders a manifest addon's template (or a k3s
// addon's configuration), or a chart addon's HelmChart resource with the
// chart embedded.
func renderAddonManifest(fsys fs.FS, a Addon, opts map[string]string) ([]byte, error) {
	data := struct{ Options map[string]string }{opts}
	switch a.Kind {
	case AddonKindManifest, AddonKindK3s:
		return renderTemplate(fsys, path.Join(a.dir, "manifest.yaml.tmpl"), data)
	case AddonKindChart:
		chart, err := fs.ReadFile(fsys, path.Join(a.dir, "chart.tgz"))
		if err != nil {
			return nil, err
		}
		values, err := renderTemplate(fsys, path.Join(a.dir, "values.yaml.tmpl"), data)
		if err != nil {
			return nil, err
		}
		hc := map[string]any{
			"apiVersion": "helm.cattle.io/v1",
			"kind":       "HelmChart",
			"metadata":   map[string]any{"name": a.Name, "namespace": "kube-system"},
			"spec": map[string]any{
				"chartContent":    base64.StdEncoding.EncodeToString(chart),
				"targetNamespace": a.Namespace,
				"createNamespace": true,
				"valuesContent":   string(values),
			},
		}
		return yaml.Marshal(hc)
	}
	return nil, fmt.Errorf("kind %s has no manifest", a.Kind)
}

func renderTemplate(fsys fs.FS, name string, data any) ([]byte, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	tmpl, err := template.New(path.Base(name)).Funcs(templateFuncs).Option("missingkey=error").Parse(string(src))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderAddons writes cfg's enabled addons into cluster name's addons share,
// replacing what was there.
func RenderAddons(name string, cfg VMConfig) error {
	dir, err := VMAddonsDir(name)
	if err != nil {
		return err
	}
	sub, err := fs.Sub(embeddings, addonsRoot)
	if err != nil {
		return err
	}
	r, err := renderAddons(sub, catalog, cfg)
	if err != nil {
		return err
	}
	return writeAddonsShare(dir, r)
}

// writeAddonsShare replaces dir's contents with r. Files are written to a
// temp name and renamed, so the guest never copies half a file.
func writeAddonsShare(dir string, r renderedAddons) error {
	mdir := filepath.Join(dir, "manifests")
	if err := os.MkdirAll(mdir, 0755); err != nil {
		return err
	}
	write := func(p string, data []byte) error {
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, data) {
			return nil
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, data, 0644); err != nil {
			return err
		}
		return os.Rename(tmp, p)
	}
	// The registries file first: k3s.yaml points at it.
	reg := filepath.Join(dir, "registries.yaml")
	if r.registries != nil {
		if err := write(reg, r.registries); err != nil {
			return err
		}
	}
	if err := write(filepath.Join(dir, "k3s.yaml"), r.k3sConfig); err != nil {
		return err
	}
	if r.registries == nil {
		if err := os.Remove(reg); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	entries, err := os.ReadDir(mdir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, ok := r.manifests[e.Name()]; !ok {
			if err := os.Remove(filepath.Join(mdir, e.Name())); err != nil {
				return err
			}
		}
	}
	for n, data := range r.manifests {
		if err := write(filepath.Join(mdir, n), data); err != nil {
			return err
		}
	}
	return nil
}

// AppliedAddons returns the enabled set the guest last confirmed, or nil if
// it never did.
func AppliedAddons(name string) map[string]bool {
	p, err := monolith.CachePath("vms", name, "addons-applied.json")
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var applied map[string]bool
	if json.Unmarshal(data, &applied) != nil {
		return nil
	}
	return applied
}

// WriteAppliedAddons records cfg's enabled set as applied in the guest.
func WriteAppliedAddons(name string, cfg VMConfig) error {
	p, err := monolith.CachePath("vms", name, "addons-applied.json")
	if err != nil {
		return err
	}
	applied := map[string]bool{}
	for _, a := range catalog {
		applied[a.Name] = AddonEnabled(cfg, a)
	}
	data, err := json.Marshal(applied)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0644)
}

// SyncAddons asks cluster name's guest to apply its addons share, and waits
// for its answer. k3s restarts when its config changed.
func SyncAddons(name string) error {
	p, err := VMAddonsSockPath(name)
	if err != nil {
		return err
	}
	conn, err := net.Dial("unix", p)
	if err != nil {
		return fmt.Errorf("cluster %q isn't accepting addon changes (is it running?): %w", name, err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "sync\n"); err != nil {
		return err
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		uc.CloseWrite()
	}
	reply, err := io.ReadAll(io.LimitReader(conn, 8192))
	if err != nil {
		return err
	}
	return parseAddonsReply(string(reply))
}

// parseAddonsReply turns cluster-addons' answer ("ok", or "error <reason>")
// into an error.
func parseAddonsReply(reply string) error {
	reply = strings.TrimSpace(reply)
	if i := strings.LastIndexByte(reply, '\n'); i >= 0 {
		reply = reply[i+1:]
	}
	switch {
	case reply == "ok":
		return nil
	case strings.HasPrefix(reply, "error"):
		msg := strings.TrimSpace(strings.TrimPrefix(reply, "error"))
		if msg == "" {
			msg = "unknown error"
		}
		return fmt.Errorf("applying addons in the cluster: %s", msg)
	case reply == "":
		return fmt.Errorf("the cluster closed the connection without an answer; its addon service may still be starting")
	}
	return fmt.Errorf("unexpected answer from the cluster: %q", reply)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
