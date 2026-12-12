package cluster

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/bubunyo/monolith/vm"
)

// addonsTimeout covers k3s restarting and an addon's images being pulled.
const addonsTimeout = 5 * time.Minute

var (
	flagAddons []string
	flagSet    []string
)

var addonsCmd = &cobra.Command{
	Use:   "addons",
	Short: "List, enable and disable the cluster's addons",
	Long: `List, enable and disable optional components of a cluster.

Addons k3s bundles (metrics-server, local-path, servicelb) are on by
default and can be turned off. Changes to a running cluster apply at once
(k3s restarts when its own components change; pods keep running); a stopped
cluster saves them for its next start.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return listAddons()
	},
}

var addonsListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List the addons and whether each is enabled",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return listAddons()
	},
}

var addonsEnableCmd = &cobra.Command{
	Use:               "enable ADDON",
	Short:             "Enable an addon (and the addons it requires)",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeAddons,
	RunE: func(cmd *cobra.Command, args []string) error {
		opts, err := parseSet(flagSet)
		if err != nil {
			return err
		}
		return setAddon(args[0], true, opts)
	},
}

var addonsDisableCmd = &cobra.Command{
	Use:               "disable ADDON",
	Short:             "Disable an addon and remove what it installed",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: completeAddons,
	RunE: func(cmd *cobra.Command, args []string) error {
		return setAddon(args[0], false, nil)
	},
}

func completeAddons(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var names []string
	for _, a := range vm.Addons() {
		names = append(names, a.Name)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

// parseSet turns --set k=v flags into options.
func parseSet(flags []string) (map[string]string, error) {
	opts := map[string]string{}
	for _, f := range flags {
		k, v, ok := strings.Cut(f, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--set %q: want KEY=VALUE", f)
		}
		opts[k] = v
	}
	return opts, nil
}

func listAddons() error {
	cfg := vm.DefaultConfig()
	exists := vm.Exists(flagName)
	if exists {
		if err := checkCluster(flagName); err != nil {
			return err
		}
		var err error
		if cfg, err = vm.ReadConfig(flagName); err != nil {
			return err
		}
	}
	applied := vm.AppliedAddons(flagName)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATUS\tVERSION\tDESCRIPTION")
	for _, a := range vm.Addons() {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.Name, addonStatus(cfg, a, applied), addonVersion(cfg, a), addonDescription(a))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	switch {
	case !exists:
		fmt.Printf("\nCluster %q doesn't exist yet; these are the defaults ('cluster start --addons' picks others).\n", flagName)
	case !vm.AddonsSupported(cfg):
		fmt.Printf("\nCluster %q was created before addon support; recreate it to change addons.\n", flagName)
	}
	return nil
}

// addonStatus is enabled or disabled, marked pending while the cluster
// hasn't applied it yet.
func addonStatus(cfg vm.VMConfig, a vm.Addon, applied map[string]bool) string {
	on := vm.AddonEnabled(cfg, a)
	s := "disabled"
	if on {
		s = "enabled"
	}
	if was, ok := applied[a.Name]; applied != nil && (!ok || was != on) {
		s += " (pending)"
	}
	return s
}

func addonVersion(cfg vm.VMConfig, a vm.Addon) string {
	switch {
	case a.Kind == vm.AddonKindK3s:
		return "k3s " + vm.K3sVersionOf(cfg)
	case a.Version != "":
		return a.Version
	}
	return "-"
}

func addonDescription(a vm.Addon) string {
	if len(a.Aliases) == 0 {
		return a.Description
	}
	return fmt.Sprintf("%s (also: %s)", a.Description, strings.Join(a.Aliases, ", "))
}

// setAddon enables or disables an addon in the cluster's config and, when
// the cluster is running, applies the change.
func setAddon(name string, enable bool, opts map[string]string) error {
	if err := checkCluster(flagName); err != nil {
		return err
	}
	a, err := vm.LookupAddon(name)
	if err != nil {
		return err
	}
	cfg, err := vm.ReadConfig(flagName)
	if err != nil {
		return err
	}
	if !vm.AddonsSupported(cfg) {
		return fmt.Errorf("cluster %q was created before addon support; recreate it ('monolith cluster rm --name %s', then start) to use addons", flagName, flagName)
	}
	if enable {
		if err := checkAddonLayout(cfg, a); err != nil {
			return err
		}
	}
	state := vm.StatusStopped
	if st, err := vm.ReadState(flagName); err == nil {
		state = st.State
	}
	if state != vm.StatusRunning && state != vm.StatusStopped {
		return fmt.Errorf("cluster %q is %s; resume it first ('monolith cluster resume --name %s')", flagName, state, flagName)
	}
	if !enable && a.Confirm != "" && vm.AddonEnabled(cfg, a) && !flagForce && !confirm(a.Confirm+" Disable "+a.Name+"?") {
		return fmt.Errorf("cancelled")
	}
	wasOn, oldPorts := vm.AddonEnabled(cfg, a), a.Ports(cfg)
	changed, err := vm.SetAddon(&cfg, a, enable, opts)
	if err != nil {
		return err
	}
	verb := "enabled"
	switch {
	case !enable:
		verb = "disabled"
	case wasOn && len(changed) > 0:
		verb = "updated"
	}
	if enable {
		warnPorts(a, a.Ports(cfg), oldPorts, wasOn)
	}
	if len(changed) == 0 {
		fmt.Printf("%s is already %s in cluster %q.\n", a.Name, verb, flagName)
		if state != vm.StatusRunning {
			return nil
		}
	}
	if err := vm.WriteConfig(flagName, cfg); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	if state != vm.StatusRunning {
		fmt.Printf("%s %s; cluster %q applies it on its next start.\n", strings.Join(changed, ", "), verb, flagName)
		return nil
	}
	if err := applyAddons(cfg); err != nil {
		return err
	}
	if len(changed) > 0 {
		fmt.Printf("%s %s in cluster %q.\n", strings.Join(changed, ", "), verb, flagName)
	}
	if enable {
		printNotes(cfg, []vm.Addon{a})
	}
	return nil
}

// warnPorts warns about the addon's newly used localhost ports that won't
// bind now: the forward keeps retrying, but the addon isn't reachable there
// until the port is free.
func warnPorts(a vm.Addon, ports, old map[string]int, wasOn bool) {
	for _, name := range sortedNames(ports) {
		p := ports[name]
		if wasOn && old[name] == p {
			continue
		}
		if err := vm.CheckLocalPort(p); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: localhost:%d (%s %s) is taken (%v); it won't answer there until it's free. Pick another port with --set %s=PORT.\n", p, a.Name, name, err, name)
		}
	}
}

func sortedNames(m map[string]int) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// printNotes prints what the enabled addons among addons have to say, e.g.
// where they answer.
func printNotes(cfg vm.VMConfig, addons []vm.Addon) {
	for _, a := range addons {
		if !vm.AddonEnabled(cfg, a) {
			continue
		}
		if note, err := a.RenderNote(cfg); err == nil && note != "" {
			fmt.Println(note)
		}
	}
}

// applyAddons renders the running cluster's addons, has the guest apply
// them, and waits until each addon is up (or gone).
func applyAddons(cfg vm.VMConfig) error {
	if err := vm.RenderAddons(flagName, cfg); err != nil {
		return fmt.Errorf("rendering addons: %w", err)
	}
	fmt.Println("Applying addons...")
	deadline := time.Now().Add(addonsTimeout)
	for {
		err := vm.SyncAddons(flagName)
		if err == nil {
			break
		}
		// The service starts with the VM; give it a moment after a boot.
		if time.Now().After(deadline) || !strings.Contains(err.Error(), "still be starting") {
			return err
		}
		time.Sleep(2 * time.Second)
	}
	if err := waitAddons(cfg, deadline); err != nil {
		return err
	}
	var on []string
	for _, a := range vm.Addons() {
		if vm.AddonEnabled(cfg, a) {
			on = append(on, a.Name)
		}
	}
	if len(on) == 0 {
		on = []string{"none"}
	}
	fmt.Printf("Addons enabled: %s.\n", strings.Join(on, ", "))
	return vm.WriteAppliedAddons(flagName, cfg)
}

// waitAddons waits for the API (k3s may have restarted), then for every
// addon's wait objects: ready when it's enabled, gone when it isn't.
func waitAddons(cfg vm.VMConfig, deadline time.Time) error {
	var server string
	var client *http.Client
	for {
		kc, err := readKubeconfig(flagName)
		if err == nil {
			if client, err = kc.Client(); err != nil {
				return err
			}
			if kc.NodeReady(client) {
				server = kc.Clusters[0].Cluster.Server
				break
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Kubernetes wasn't ready again within %s; see /var/log/k3s.log in the VM ('monolith vm attach %s')", addonsTimeout, flagName)
		}
		time.Sleep(2 * time.Second)
	}
	for _, a := range vm.Addons() {
		on := vm.AddonEnabled(cfg, a)
		for _, w := range a.Wait {
			for {
				done, err := deploymentDone(client, server, w.Deployment, on)
				if err == nil && done {
					break
				}
				if time.Now().After(deadline) {
					what := "ready"
					if !on {
						what = "removed"
					}
					if err == nil {
						err = fmt.Errorf("not %s yet", what)
					}
					return fmt.Errorf("addon %s: deployment %s wasn't %s within %s: %w", a.Name, w.Deployment, what, addonsTimeout, err)
				}
				time.Sleep(2 * time.Second)
			}
		}
	}
	return nil
}

// deploymentDone reports whether deployment ref (namespace/name) has a
// ready replica (want) or doesn't exist (!want).
func deploymentDone(client *http.Client, server, ref string, want bool) (bool, error) {
	ns, name, ok := strings.Cut(ref, "/")
	if !ok {
		return false, fmt.Errorf("bad deployment %q", ref)
	}
	resp, err := client.Get(fmt.Sprintf("%s/apis/apps/v1/namespaces/%s/deployments/%s", server, ns, name))
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return !want, nil
	case resp.StatusCode != http.StatusOK:
		return false, fmt.Errorf("GET deployment %s: %s", ref, resp.Status)
	case !want:
		return false, nil
	}
	var d struct {
		Status struct {
			ReadyReplicas int `json:"readyReplicas"`
		} `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return false, err
	}
	return d.Status.ReadyReplicas > 0, nil
}

// enableAddons enables the --addons names in cfg.
func enableAddons(cfg *vm.VMConfig, names []string) error {
	for _, n := range names {
		a, err := vm.LookupAddon(strings.TrimSpace(n))
		if err != nil {
			return err
		}
		// A new cluster's disk gets the current layout.
		if vm.Exists(flagName) {
			if err := checkAddonLayout(*cfg, a); err != nil {
				return err
			}
		}
		if _, err := vm.SetAddon(cfg, a, true, nil); err != nil {
			return err
		}
	}
	return nil
}

// checkAddonLayout refuses an addon the cluster's disk is too old for.
func checkAddonLayout(cfg vm.VMConfig, a vm.Addon) error {
	if vm.AddonSupported(cfg, a) {
		return nil
	}
	return fmt.Errorf("cluster %q was created before %s could run in it; recreate it ('monolith cluster rm --name %s', then start) to use %s", flagName, a.Name, flagName, a.Name)
}

func init() {
	addonsCmd.AddCommand(addonsListCmd, addonsEnableCmd, addonsDisableCmd)
	addonsCmd.PersistentFlags().StringVarP(&flagName, "name", "n", defaultName, "cluster VM name")
	_ = addonsCmd.RegisterFlagCompletionFunc("name", func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		names, _ := clusterNames()
		return names, cobra.ShellCompDirectiveNoFileComp
	})
	addonsEnableCmd.Flags().StringArrayVar(&flagSet, "set", nil, "addon option KEY=VALUE (repeatable; saved)")
	addonsDisableCmd.Flags().BoolVarP(&flagForce, "force", "f", false, "disable without asking")
}
