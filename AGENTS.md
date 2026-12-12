# AGENTS.md

## Build & Run

```bash
make build   # builds to ./bin/monolith AND codesigns with entitlements.plist
make run     # builds and runs: monolith vm run (auto-generated name)
make lint    # gofmt check + go vet (CI also runs golangci-lint with .golangci.yml)
make test     # unit tests (no VMs)
make test-e2e # build, then the end-to-end suite in e2e/ (real VMs; see Tests)
make release VERSION=vX.Y.Z  # lint, unit and e2e tests, then tag and push (starts the Release workflow)
make dist    # dist/monolith_<version>_darwin_arm64.tar.gz + checksums.txt from bin/monolith
make init    # cross-compile monolith-init (container VMs' PID 1) into vm/guestinit/files; build runs it
make proto   # regenerate containerinit/agentpb from agent.proto (needs only Go: buf + plugins via go run/install)
```

`make build` stamps `VERSION` (default `git describe --tags --always --dirty`) into `monolith --version` via `-X github.com/bubunyo/monolith/cli.version`. `CODESIGN_FLAGS` adds codesign options (releases use `--options runtime --timestamp`, which notarization needs; VMs, the docker host and k3s were verified to work under the hardened runtime).

`go build` alone is not enough. The binary **must** be codesigned with `entitlements.plist` (grants `com.apple.security.virtualization`) or it will crash at runtime. Always use `make build`. Set `CODESIGN_IDENTITY` env var to override the signing identity (defaults to ad-hoc signing with `-`). See `docs/codesigning.md` for setup instructions.

## CLI

```bash
# VM lifecycle
monolith vm run [name]                                      # boot a VM (creates on first run, reattaches if running)
monolith vm run [name] --image alpine                       # base image: alpine (default for new VMs), kata or docker
monolith vm run [name] --network-mode shared                # boot with shared vmnet networking (macOS 26+)
monolith vm run [name] --network-mode shared --network lan  # join named network "lan"
monolith vm run [name] --network-mode host --host-interface en0  # bridge to physical NIC
monolith vm run [name] --network-mode isolated              # isolated network (macOS 26+)
monolith vm run [name] --network-mode none                  # no network device (air-gapped)
monolith vm run [name] --network-mode user                  # user-mode networking in the daemon (gvisor-tap-vsock)
monolith vm run [name] --log-console PATH                  # tee raw guest console output to PATH from boot
monolith vm run [name] --verbose                            # keep every boot step's output on screen
monolith vm attach <name>     # attach to a running VM's serial console (one client at a time)
monolith vm pause <name>      # pause vCPUs in memory
monolith vm resume <name>     # resume from pause or suspend
monolith vm suspend <name>    # snapshot VM state to disk (restore needs the Mac unlocked, see Gotchas)
monolith vm stop <name>       # stop: request shutdown, force after 10s (--force: immediately). On a suspended VM, discards the snapshot
monolith vm list              # table: name, state, image, ip, net, cpus, mem, disk, uptime
monolith vm rm <name>         # delete a VM (prompts for confirmation)
monolith vm prune             # remove all stopped VMs (not containers: container prune)
monolith vm top <name>        # bubbletea TUI dashboard for a running VM
monolith vm logs <name>       # stream the daemon log for a VM

# Named networks
monolith network create <name>                    # create + start a named shared network daemon
monolith network create <name> --mode isolated    # create + start an isolated network daemon
monolith network start <name>                     # start the daemon for an existing named network
monolith network stop <name>                      # stop the daemon (network config persists)
monolith network list                             # list networks with attached VMs
monolith network rm <name>                        # stop daemon and delete the named network
monolith network logs <name>                      # stream the daemon log

# Docker hosts (Colima-style); every command but list and use takes -n/--name (default docker-lith-default)
monolith docker use [name] [--start]              # switch the docker CLI to another host's context (no boot unless --start; no name: print current); alias switch
monolith docker start [--cpus N --memory 2G]      # boot (or resume) the VM, wait for dockerd, make context docker-<name> current
monolith docker start --disk 40G                  # data disk size (default 20G, sparse; saved; a stopped VM's disk can grow, never shrink)
monolith docker start --engine containerd         # new VM with containerd + nerdctl + BuildKit instead of dockerd (fixed at creation)
monolith docker nerdctl [-n N] run -d nginx       # run nerdctl in a containerd host (args pass through; -it gets a TTY)
monolith docker start --rosetta                   # run linux/amd64 images with Rosetta (opt-in, saved; --rosetta=false to turn off)
monolith docker link-socket [--unlink]            # sudo-symlink /var/run/docker.sock to the host's docker.sock

# Clusters: a single-node k3s in a VM (image cluster, user mode); every command but list and use takes -n/--name (default cluster-default)
monolith cluster use [name] [--start]             # make kubectl context cluster-<name> current (no boot unless --start; no name: print current); alias switch
monolith cluster start [--cpus N --memory 4G --k3s-version v1.36.5+k3s1]  # boot (or resume) it, wait for the node, merge kubectl context cluster-<name> and make it current
monolith cluster start --rosetta                  # pods run x86-64 binaries with Rosetta (opt-in, saved; images must be labelled arm64)
monolith cluster pause | resume                   # save the whole VM to disk and stop it / restore it (pods carry on)
monolith cluster stop [--force]                   # stop it (state persists); on a paused cluster, discards the snapshot after asking
monolith cluster kubeconfig                       # print the standalone kubeconfig (context cluster-<name>)
monolith cluster list [-q]                        # clusters: state, k3s version, context (* = current), cpus, mem, data, API address, service ports (-q: names only)
monolith cluster load [-j 3] [-f FILE|-] [--platform P] [--from docker[:NAME]] [-i ARCHIVE] IMAGE...  # images into the node's containerd, no registry
monolith cluster rm [--force]                     # delete the VM and its kubectl context (the previous current context comes back)
monolith cluster addons [list]                    # addons: NAME STATUS (enabled/disabled, "(pending)" until applied) VERSION DESCRIPTION
monolith cluster addons enable|disable ADDON [--set k=v] [--force]  # running: applied at once; stopped: saved for the next start
monolith cluster start --addons a,b               # enable addons (saved)

# Repo sandboxes (untrusted code); the repo is the git root, else an existing parent sandbox, else cwd
monolith sandbox activate [--image I --network outbound|none|allow --allow host:port]  # shell in the repo's sandbox
monolith sandbox exec -- CMD                      # one command, exits with its status
monolith sandbox diff [-p] [PATH...]              # A/M/D vs the Mac's copy
monolith sandbox apply PATH...|--all [--yes]      # copy changes to the Mac
monolith sandbox reset|status|list|stop|rm
monolith docker pause                             # save the whole VM to disk and stop it (vm suspend)
monolith docker resume                            # restore it, wait for dockerd and the clock, make its context current
monolith docker stop [--force]                    # stop it (data persists); on a paused VM, discards the snapshot after asking
monolith docker list [-q]                         # (-q: names only) docker VMs: state, engine, context (* = current), cpus, mem, data, ports
monolith docker rm [--force]                      # delete the VM and its docker context
monolith docker env                               # print: export DOCKER_HOST=unix://…/vms/<name>/docker.sock

# Containers, each in its own VM (alias c); images pulled and converted into ~/.monolith/images
monolith container run [-d] [-it] [--rm] [-n|--name N] [-e K=V] [--env-file F] [-w DIR] [-u USER] [--entrypoint E] [--cpus N] [-m 512M] [--disk 8G] [--pull missing|always|never] [-p [127.0.0.1:][HOST:]CONTAINER[/udp]]... IMAGE [CMD...]
monolith container ps [-a] [-q]                   # NAME IMAGE COMMAND CREATED STATUS (Up …, Exited (N) …, Created) PORTS
monolith container logs [-f] [-n N] NAME          # the container's console output (console.log)
monolith container stop [-t 10] NAME...           # the image's STOPSIGNAL (default SIGTERM), SIGKILL after -t
monolith container start [-a] NAME...             # boot again with the same disk; -a attaches and exits with the code
monolith container attach NAME                    # -t containers: Ctrl+P Ctrl+Q detaches
monolith container rm [-f] NAME...                # -f kills running ones first
monolith container prune [-f]                     # remove stopped containers (asks; size = what each wrote)
monolith container image prune [-a] [-f]          # untagged images (-a: every image no container uses) + unused layers
monolith container pull IMAGE | images | rmi [-f] IMAGE...

# Version and updates
monolith --version                                # also says whether it's the latest release (2s check; MONOLITH_NO_UPDATE_CHECK=1 skips)
monolith update [--check] [--version vX] [--force]  # install the latest release (or vX) over this binary
```

If no name is given to `run`, one is auto-generated as `lith-NNNNN` (random 5-digit number). VM names must be lowercase alphanumeric with hyphens, max 63 characters (valid hostnames). The `network` command is also aliased as `net`.

## Tests

```bash
make test                        # unit tests (go test -short ./...; -short skips oci's slow image conversions)
go test -run TestParseKube ./vm  # single unit test
make test-e2e                    # end-to-end: real VMs through the CLI (e2e/, build tag e2e)
make test-e2e RUN=TestDocker     # one suite: TestContainer, TestSandbox, TestDocker, TestCluster, TestClusterLoad, TestVMDaemon, TestKataVM, TestNetworkSubnet
```

**Unit tests never boot a VM**, so `go test ./...` is safe anywhere monolith builds, and it's what CI runs. Everything that boots a VM or creates a vmnet network is in `e2e/`, behind `//go:build e2e`:

- It drives the real binary (`MONOLITH_BIN`, else `../bin/monolith`), mostly through the CLI as a user would; `vm`/`net` exported helpers only where the CLI has no equivalent (spawning `__vmd`, reading state).
- `TestMain` sets `HOME` to `MONOLITH_E2E_HOME` (default `~/.cache/monolith-e2e`, at most 60 bytes because VM socket paths must fit macOS's 104-byte limit) and unsets `DOCKER_HOST`, `DOCKER_CONTEXT` and `KUBECONFIG`. VMs, docker contexts and kubeconfig therefore never touch the user's. The download caches (`alpine`, `kata`, `k3s`, `images`, `container`) are symlinked from the user's real `~/.monolith` (`linkCaches`), so nothing is fetched twice; the suite's pulls land in the user's image store. The cluster suite uses its own `KUBECONFIG` seeded with a stand-in user context, to check that `cluster rm` brings it back.
- It needs an unlocked Mac (restores), internet, the docker CLI and kubectl; a missing tool fails the suite rather than skipping it. Suites run one at a time (`-p 1`); VM names start with `e2e-` and each suite removes its VMs.
- `make test-e2e` builds with `--options runtime` (the hardened runtime releases use) before running, with a 75 min timeout.
- GitHub's macOS runners are VMs without nested virtualization, so the suite runs on the maintainer's Mac before each release: `make release VERSION=vX.Y.Z` checks the tree (clean, on master, in sync with origin, tag new), runs `make lint test test-e2e`, then tags and pushes, which starts the Release workflow.

## CI and Releases

GitHub Actions, all on `macos-15` (Apple Silicon) because of cgo and Virtualization.framework:

- `.github/workflows/ci.yml` (push to master, PRs): `make lint`, `go mod tidy` check, golangci-lint (pinned v2.15.0, config `.golangci.yml`: standard linters minus `errcheck`, since cleanup errors are ignored on purpose, and staticcheck minus `ST1005`, since CLI errors are user-facing sentences); ad-hoc signed `make build`, checks that the signature carries the virtualization entitlement, `make test`, uploads the binary as an artifact; govulncheck; actionlint (with shellcheck) on the workflows.
- `.github/workflows/release.yml` (tag `v*`; `-` in the tag makes a prerelease): lint and test, then build with `VERSION=<tag>`. With the `MACOS_CERTIFICATE` secrets it imports a Developer ID certificate into a temporary keychain and signs with the hardened runtime and a timestamp; with the `NOTARY_*` secrets it notarizes (a bare binary can't be stapled; Gatekeeper fetches the ticket online). Without secrets it ad-hoc signs and warns. Then `make dist`, a build provenance attestation, and `gh release create --generate-notes`. Secrets and the release steps are in `docs/releasing.md`.
- `.github/dependabot.yml`: weekly grouped updates for Go modules and actions.
- `install.sh`: `curl -fsSL https://raw.githubusercontent.com/bubunyo/monolith/master/install.sh | bash`. Checks macOS/arm64, resolves the latest tag (or `MONOLITH_VERSION`), downloads the `make dist` archive and `checksums.txt`, verifies both and the code signature, installs to `MONOLITH_INSTALL_DIR` (default `/usr/local/bin`, sudo if not writable). `MONOLITH_BASE_URL` points it at a mirror or a local test server. Shellchecked in CI.
- `monolith update` (`update/`, `cli/update.go`) does in Go what install.sh does, over the running binary (`os.Executable`, symlinks resolved): latest tag from the GitHub API (`MONOLITH_RELEASES_URL` overrides it), archive and `checksums.txt` from `MONOLITH_BASE_URL` (as install.sh), sha256, `codesign --verify` and the virtualization entitlement, then a copy renamed into place, or `sudo install` when the directory isn't writable. It refuses to replace a development build (`IsRelease`: not a plain semver tag, e.g. a `git describe` past one) without `--force`. Running VM and network daemons keep the old binary, and a VM can only join a named network started by the same build (CDHash), so it lists them to restart. `monolith --version` adds `(latest)`, an `Update available` line, or `(development build; …)` through cobra's version template; it prints the bare version when the check fails.
- `vendor/` is not committed (ignored by the maintainer's global gitignore), so CI builds in module mode.

## Platform Constraint

macOS + aarch64 only. The entire codebase depends on Apple Virtualization.framework via upstream `github.com/Code-Hex/vz/v4`, v4.0.0 or later (the first release with vmnet support, macOS 26+; needs cgo and the Xcode Command Line Tools). The previous `norio-nomura/vz/v3` fork was dropped: its `NewFileHandleSerialPortAttachment` always returned nil, so guest console output was silently discarded (issue 0001). No cross-platform build targets exist.

## Package Layout

The repo is a single Go module: package `vm` (VM daemon, client, state, disk/kernel), package `net` (vmnet, named-network daemons, IP discovery), a small root package `monolith` with code both share (logging, cache paths, process and codesign helpers), and the `cli/` package tree. Imports go one way: `vm` → `net` → `monolith`. The CLI never touches `vz` directly — it spawns and talks to per-VM daemons over unix sockets.

```
monolith/
  cmd/monolith/main.go   — CLI entry point, calls cli.Execute()
  cli/
    root.go               — root cobra command, registers vm + network + docker + sandbox + container + update subcommands
    update.go             — "update" (self-update) and the --version release note
    netd.go               — hidden "__netd" command, entry point for the network daemon process
    vmd.go                — hidden "__vmd" command, entry point for the per-VM daemon process
    vm/
      vm.go               — "vm" parent command (registers all subcommands)
      run.go              — "vm run [name]" with --cpus, --memory, --network-mode, --network, --host-interface
      boot.go             — vm run's boot as steps (Image, Start, then the guest's BootSteps), console handoff, Ctrl+C
      attach.go           — "vm attach <name>" attaches to the daemon's console (boot log replayed from console_bus)
      pause/resume/suspend/stop.go — control-plane commands sent over the daemon socket
      list.go             — "vm list" reads vms/ directory, prints table
      rm.go               — "vm rm <name>" with confirmation prompt
      prune.go            — "vm prune" removes all stopped VMs
      logs.go             — "vm logs <name>" tails the daemon log
      top.go / top_model.go — bubbletea TUI dashboard for a running VM
      helpers.go          — shared CLI utilities (name resolution, prompts, formatting)
    network/
      network.go          — "network" parent command (alias "net")
      create.go           — "network create <name>" writes config and starts daemon
      start.go / stop.go  — start/stop the daemon for an existing named network
      list.go             — "network list" shows networks with attached VMs
      rm.go               — "network rm <name>" stops daemon and removes network
      logs.go             — "network logs <name>" tails the daemon log
      topology.go         — topology view helper
      style.go            — shared lipgloss styles for network output
    docker/
      docker.go           — "docker start|stop|pause|resume|rm|env" for Docker host VMs (image docker, user mode), --engine
      ssh.go              — "docker nerdctl": execs ssh to the containerd host's internal sshd via ssh.sock
      link.go             — "docker link-socket": sudo ln -sfn docker.sock /var/run/docker.sock (refuses non-symlinks)
      use.go              — "docker use": switch the docker context to another host; host-name completion
      context.go          — creates/selects/removes the docker CLI context docker-<name> (shells out to docker)
      list.go             — "docker list": docker VMs with context and forwarded ports (from the daemon's status reply)
    cluster/
      cluster.go          — "cluster start|stop|pause|resume|rm|list|kubeconfig" (image cluster, user mode)
      load.go             — "cluster load": image list, registry/docker-host/archive sources, concurrency, summary
      addons.go           — "cluster addons list|enable|disable", start --addons, applyAddons (sync + wait for deployments)
      use.go              — "cluster use": make another cluster's kubectl context current
    sandbox/
      sandbox.go          — "sandbox activate|exec|status|list|stop|rm": per-repo docker image VM, shell container, sessions
      firewall.go         — network policy as iptables rules applied in the VM via a privileged helper container
      devcontainer.go     — shell image from --image, .devcontainer (image or build.dockerfile, JSONC), or the default
      layer.go            — "sandbox diff|apply|reset": the overlay's writable layer vs the Mac's copy
    container/
      container.go        — "container" parent command (alias c); container listing/lookup, STATUS text
      run.go              — "container run": resolve/pull the image, build the spec (entrypoint/cmd/env/user/workdir),
                            CreateContainer, boot, attach in the foreground (exit code, --rm)
      manage.go           — "container ps|logs|stop|start|rm|attach"
      ports.go            — "run -p": parsePublish, host port pick/check, the PORTS column
      images.go           — "container pull|images|rmi"
      prune.go            — "container prune", "container image prune"
  vm/                     — package vm: everything about a single VM. Imports net and the root package.
    vmd.go                — RunDaemon(name, restore, consoleLogPath): the per-VM daemon. Owns vz.VirtualMachine,
                            listens on a unix socket, dispatches console-attach and control
                            (pause/resume/suspend/stop/status/resize) requests.
    client.go             — client side of the daemon protocol (AttachConsole = DialConsole + RelayConsole,
                            SendControlCommand, SpawnVMDaemon).
    bootsteps.go          — BootSteps(cfg) per image and WatchBoot, which follows them through the console.
    preplog.go            — download progress lines for Prepare's log.
    console_bus.go        — drains the console PTY from boot; 64 KiB ring buffer replayed to the attached client.
    protocol.go           — wire types shared by client and daemon.
    config.go             — VMConfig (CPUs, Memory, NetworkMode, NetworkName, HostInterface, Image, MAC).
                            Per-VM config at vms/<name>/config.json. Defaults: 1 vCPU, 512 MiB, NAT, alpine.
    state.go              — VMState/VMStatus, state.json lifecycle, host-side process stats, DiscardSuspended.
    image.go              — Image interface (Prepare(name, log) → BootSpec), LookupImage, ValidImages, Exists.
    image_kata.go         — kata image: fetch kernel + rootfs from GHCR, dm-verity command line.
    image_alpine.go       — alpine image: wraps alpine_kernel.go + alpine_disk.go.
    image_docker.go       — docker image: alpine + embeddings/docker overlay (+ embeddings/containerd for that engine),
                            sparse data.img (datadisk.go), virtio-fs shares (hostShares); EngineDocker/EngineContainerd, EngineOf.
    bindcheck.go          — /Users + /var/folders shares (hostShares, sharedRoots, GuestLayoutTempShare) and relayDockerAPI,
                            which refuses container creates whose bind sources the guest can't see.
    image_cluster.go      — cluster image: alpine + embeddings/cluster overlay, sparse data.img, k3s (ro, tag k3s) and
                            kubeconfig (rw, tag kube) shares, addons share (ro, tag addons; layout 8); ImageCluster.
    addons.go             — cluster addon catalog (embeddings/cluster/addons/<name>/addon.yaml), SetAddon (requires, options),
                            RenderAddons (k3s.yaml disable list + manifests into vms/<name>/addons), SyncAddons, applied record.
    cluster.go            — clusterServices: forwards 127.0.0.1:<kube_port> to the guest's k3s API, and LoadBalancer/NodePort
                            service ports (listed through that API) via portForwarder.
    portfwd.go            — portForwarder: polls a VM's published ports and keeps localhost TCP/UDP forwards (docker + cluster),
                            direct or through the guest's loopback relay; portKey, serveRelay; ForwardedPorts/FormatPorts.
    portlisten.go         — listenLocalTCP: localhost listener for a forward; ports below 1024 on the wildcard, loopback-only.
    sshkey.go             — per-VM ed25519 key for the containerd engine's internal sshd.
    datadisk.go           — docker data disk size: DefaultDataDiskSize (20 GiB), create/grow (ensureDataDisk), CheckDataDiskSize.
    k3s.go                — k3s download/verify into the cache (ensureK3s), DefaultK3sVersion, GuestLayout(+per-feature minimums),
                            FreeLocalPort.
    rosetta.go            — CheckRosetta (vz Rosetta availability); share tag and cmdline arg.
    load.go               — LoadImage: an image tarball to a cluster's load.sock, and the guest's answer.
    fswatch.go            — relayFileEvents: FSEvents on /Users → guest port 2379, which touches each path (inotify).
    sandbox.go            — SandboxConfig (repo, image, network, allow), policies, parseListeningPorts, GuestLayoutSandbox.
    container.go          — ContainerConfig, ImageContainer (Prepare: Kata kernel + initrd + rootfs.img clone), CreateContainer
                            (clonefile), exit.json, containerAgent (the daemon's vsock side of monolith-init).
    container_attach.go   — AttachContainer (tty: raw, Ctrl+P Ctrl+Q; no tty: signals forwarded), WaitContainerExit.
    container_agent.go    — containerAgent: the daemon's ttRPC client of monolith-init (Start/Wait/Shutdown, Signal, ResizeTTY).
    container_ports.go    — PublishedPort; startContainerPorts: portForwarder over a container's fixed -p list.
    guestinit/            — embeds monolith-init (files/, built by `make init`) and writes the shared cpio initrd.
    docker.go             — daemon-side services: engine socket relay (docker.sock via relayDockerAPI, or ssh.sock) and the
                            published ports to forward (from dockerd's API or `nerdctl ps --format json`).
    alpine_kernel.go      — DefaultKernel() downloads Alpine ISO, extracts/decompresses kernel+initrd.
                            DefaultRootFS() downloads minirootfs tarball.
    alpine_disk.go        — DefaultDisk(tarball, modloop, name, overlays...) creates the per-VM 1 GiB ext4 disk image
                            and writes guest config files from embeddings/manifest.yaml plus overlay manifests
                            (embeddings/docker/manifest.yaml) (go:embed needs them inside vm/).
    paths.go              — VMsDir, VMDir, VMSockPath, VMSuspendPath, VMLogPath, VMMachineIDPath, VMDockerSockPath,
                            VMKubeDir, VMKubeconfigPath, VMSSHKeyPath, VMSSHSockPath.
    keybag.go             — keybagLocked() (MobileKeyBag via dlopen, cgo): restore is refused while the Mac is locked.
    *_test.go             — unit tests (no VMs; those are in e2e/).
  oci/                    — image store (~/.monolith/images): pull (go-containerregistry, Docker keychain),
                            refs, Lookup by ref or ID prefix, Remove; Convert flattens layers into a sparse ext4 disk.
                            load.go/loadview.go: cluster load's Resolve, Relabel, Fetch, WriteTarball and progress view.
  containerinit/          — shared by monolith-init and the daemon: Spec, Command (entrypoint/cmd), env, ResolveUser,
                            LookPath, ResolvConf, LinuxSignal, VsockPort. No Linux-only code.
    agentpb/              — the Agent ttRPC API: agent.proto, and agent.pb.go / agent_ttrpc.pb.go generated by
                            `make proto` (buf with protoc-gen-go and protoc-gen-go-ttrpc, pinned; buf.yaml,
                            buf.gen.yaml at the root). Generated code is committed.
  cmd/monolith-init/      — PID 1 of container VMs (linux/arm64, static): main_linux.go (setup, mounts, reaping, shutdown),
                            agent_linux.go (the Agent ttRPC service), grow_linux.go; main_other.go is a stub for the Mac.
  update/                 — latest release lookup, version comparison (x/mod/semver), download + checksum, codesign check, Replace.
  e2e/                    — //go:build e2e: real-VM suites through the CLI (container, sandbox, docker, cluster, vm, network);
                            main_test.go isolates HOME and holds the helpers. `make test-e2e`.
  internal/ansi/          — terminal helpers: IsTerminal, UseColor, Paint, Size, Plain (console output → text).
  internal/kubeconfig/    — the cluster's kubeconfig: parse/rewrite k3s's file, merge into, switch to (Use) and remove from the
                            user's, TLS config, readiness check.
  internal/steps/         — the step view (vm run): running step's last 12 lines, finished steps folded to a line.
  net/                    — package net: networking. Imports only the root package (never vm).
                            Callers that also use the standard library import it as `mnet`.
    modes.go              — network mode constants (NetworkNAT, NetworkShared, …) and ValidNetworkModes.
    network.go            — ConfigureNetwork(vmCfg, mode, networkName, hostInterface, mac): builds a VM's
                            network device (NAT, vmnet shared/isolated, bridged, user, or none).
    usernet.go            — UserNetwork: gvisor-tap-vsock virtual network for "user" mode, DialGuest.
    netd.go               — RunNetworkDaemon() (vmnet.ShareNetwork), joinNamedNetwork()
                            (vmnet.ReceiveNetwork), network config/PID persistence, packet monitor.
    launchd.go            — StartNetworkDaemon()/StopNetworkDaemon(): per-network launchd job
                            (plist, launchctl bootstrap/bootout), Mach service naming.
    ip.go                 — LookupIPForMode (DHCP leases + ARP fallback), VmenetForMAC, NetworkStats.
    paths.go              — NetworksDir, NetworkDir, NetworkLogPath.
  paths.go                — CachePath(): root of every ~/.monolith path.
  privatesize.go          — PrivateSize(path): a file's bytes not shared with its APFS clones.
  process.go              — ProcessAlive(pid).
  logger.go / logs.go     — Logger and log-file streaming used by both daemons and `logs` commands.
  entitlements.go         — runtime entitlement checks and OwnCodeRequirement() (CDHash of this binary).
  entitlements.plist      — codesigning entitlements (com.apple.security.virtualization).
  docs/                   — codesigning.md, networking.md, vm.md (deeper references).
```

### Daemon model

Every running VM is a separate `monolith __vmd <name>` process. The `vm run` CLI command spawns this daemon, the daemon owns the `vz.VirtualMachine`, and all subsequent CLI commands (`attach`, `pause`, `resume`, `suspend`, `stop`, `top`, `list` for live status) go through the daemon's unix socket at `~/.monolith/vms/<name>/daemon.sock`. Only one console client may attach at a time; a second gets a NACK (`0xFF`). `console_bus.go` drains the PTY continuously from before boot and replays the last 64 KiB to whoever attaches, so early kernel output is not lost.

Socket protocol (first byte selects the request type, see `protocol.go`):
- `0x01` console attach: daemon ACKs with `0x01`, then raw console bytes flow both ways. Nothing else is ever sent on this stream.
- `0x02` control: 4-byte big-endian length + JSON `ControlRequest` (`pause`, `resume`, `suspend`, `stop`, `status`, `resize`), answered the same way with a `ControlResponse`. `vm attach` sends `resize` (rows/cols) on attach and on `SIGWINCH` over a separate control connection; the daemon applies it to the host PTY with `TIOCSWINSZ`. The guest's `hvc0` does not see host PTY size changes, so the guest still needs `stty rows R cols C` to match. This is also what enables `restore` (resume from a suspended snapshot) on the next `vm run`.

## Network Modes

Six network modes are supported via the `--network-mode` flag on `vm run`:

| Mode | Flag | Implementation | Requires |
|------|------|---------------|----------|
| `nat` (default) | `--network-mode nat` | `VZNATNetworkDeviceAttachment` | macOS 11+ |
| `shared` | `--network-mode shared` | `vmnet.ModeShared` + `vz.NewVMNetNetworkDeviceAttachment` | macOS 26+ |
| `host` | `--network-mode host --host-interface en0` | `VZBridgedNetworkDeviceAttachment` | `com.apple.vm.networking` entitlement (requires provisioning profile or SIP disabled) |
| `isolated` | `--network-mode isolated` | `vmnet.ModeHost` + `vz.NewVMNetNetworkDeviceAttachment` | macOS 26+ |
| `none` | `--network-mode none` | No network device | - |
| `user` | `--network-mode user` | gvisor-tap-vsock in the VM daemon, via `VZFileHandleNetworkDeviceAttachment` | - |

- **nat**: Standard NAT networking. VM gets IP from macOS DHCP server. No inter-VM communication.
- **shared**: macOS 26 vmnet SharedMode. NAT + inter-VM communication (when sharing the same `vmnet.Network` instance). Configurable subnets, DHCP reservations, port forwarding.
- **host**: Bridged directly to a physical NIC (e.g. en0). VM gets IP from the router. Per-VM network stats not available.
- **isolated**: macOS 26 vmnet HostMode. VM can talk to host only, no NAT, no inter-VM communication.
- **none**: Air-gapped. No network device attached to the VM.
- **user**: User-mode networking, as in Lima/Colima and Podman machine. The guest NIC is attached to one end of a `SOCK_DGRAM` socket pair carrying raw Ethernet frames (vfkit protocol); `net/usernet.go` runs gvisor-tap-vsock's userspace TCP/IP stack on the other end inside the VM daemon. The guest gets `192.168.127.2` by static DHCP lease for its MAC (gateway/DNS `192.168.127.1`; `192.168.127.254` is NATed to the Mac's `127.0.0.1`). Guest connections are re-opened by the daemon process, so outbound traffic works wherever the Mac is online, including Macs whose endpoint security drops vmnet's forwarded traffic. The Mac can't reach the guest by IP; the daemon reaches it with `UserNetwork.DialGuest`. Each VM gets its own private network (no inter-VM traffic). Required by the docker image.

The network mode is persisted in `config.json` and reused on subsequent boots.

## Named Networks

Named networks allow multiple VMs to share the same vmnet.Network instance, enabling inter-VM communication for `shared` and `isolated` modes.

### Architecture

vz v4 shares a vmnet network between processes only through a **launchd Mach service** (`vmnet.ShareNetwork` / `vmnet.ReceiveNetwork`); the serialization is an opaque XPC object with no byte encoding. So each named network runs as a per-user launchd job:

1. `monolith network create|start <name>` writes `~/.monolith/networks/<name>/launchd.plist` (label and Mach service `dev.monolith.network.<name>`, `ProgramArguments` = this binary + `__netd <name> <mode> [--verbose]`) and loads it with `launchctl bootstrap gui/<uid>`. Nothing is installed in `~/Library/LaunchAgents`, so jobs don't survive logout.
2. The daemon creates the `vmnet.Network` (applying `user_subnet` via `vmnet.WithIPv4Subnet`), writes the actual subnet to `config.json`, publishes it with `vmnet.ShareNetwork`, then writes its PID file. The PID file is what `IsNetworkDaemonAlive` checks.
3. A VM started with `--network <name>` calls `vmnet.ReceiveNetwork` on that service (5s timeout) and attaches with `vz.NewVMNetNetworkDeviceAttachment`.
4. `monolith network stop|rm` runs `launchctl bootout`, which SIGTERMs the daemon and unregisters the service. Killing the daemon directly leaves the job loaded (`network start` boots out stale jobs first).

### Peer authentication

Both `ShareNetwork` and `ReceiveNetwork` require a code signing requirement for the other side. monolith uses `cdhash H"<hash>"` of its own binary (`OwnCodeRequirement()` in `entitlements.go`), so only the exact same build can join. **Rebuilding or re-signing changes the hash**: after `make build`, restart running networks (`monolith network stop <n> && monolith network start <n>`) or VMs will time out joining them.

## Base Images

The guest OS is pluggable (`vm.Image`, `vm/image.go`). `vm run --image kata|alpine` picks one and saves it in `config.json`. New VMs default to **alpine** (kata until the sandbox release: its guest is a read-only appliance for kata-agent, which monolith doesn't drive, so it suits only throwaway VMs). Existing VMs keep the image saved in their config. A VM whose config has no `image` field, or whose directory has a `disk.img` but no config, is treated as **alpine**, so pre-existing VMs keep booting from their disks. `vm run` calls `Image.Prepare` in the foreground before spawning the daemon, so first-run downloads are visible and can't trip the daemon's 10s socket timeout; the daemon calls it again (cached, instant, logging to `io.Discard`). `vm run` shows the boot as steps, see [Boot steps](#boot-steps). Both images share the daemon, console, networking and control plane.

| | kata | alpine (default) | docker |
|---|---|---|---|
| Kernel | Kata 4.3.1 `vmlinux` (raw ARM64 Image, no modules, virtio/vsock/dm-verity built in) | Alpine 3.21 `vmlinuz-virt` + `initramfs-virt` from the ISO | same as alpine |
| Root disk | Kata Ubuntu 26.04 rootfs image, **read-only, shared by all kata VMs** | per-VM writable 1 GiB ext4 `disk.img` | alpine `disk.img` + `embeddings/docker` overlay, plus a 64 GiB sparse `data.img` (`/dev/vdb`) on `/var/lib/docker` |
| Persistence | none (ephemeral; tmpfs only) | disk persists across boots | both disks persist |
| Init / shell | systemd → `kata-containers.target` → kata-agent; `agent.debug_console` gives a root bash on hvc0 | busybox init, autologin as `mono` | busybox init runs `docker-setup`, then respawns dockerd and the API relay; autologin as `mono` |
| Network config | kernel `ip=dhcp` (no DHCP client or resolv.conf in the image) | `udhcpc` via `dhcp-configure` | `udhcpc`; network mode must be `user` |
| Hostname | `systemd.hostname=<vm name>` | `/etc/hostname` + inittab | same as alpine |
| Download | ~65 MB, once | ~64 MB, once | alpine assets + ~70 MB of apk packages inside the VM on first boot |

### Boot steps

`vm run` shows a boot like `docker buildx` shows a build (`cli/vm/boot.go`, `internal/steps`): each step streams its output in a 12-line window (fewer on a short terminal), then folds to `✔ Title  summary  1.2s`. Off a terminal each line is printed once as `[step] text`; `--verbose` keeps every line of finished steps. A failed step stays open with its last lines. Steps:

1. **Image**: `Prepare`'s log (downloads with progress every 10%, ISO extraction, disk creation); `(cached)` when it logged nothing.
2. **Start**: lines the daemon appends to `daemon.log` while `SpawnVMDaemon` waits for the socket.
3. **Guest steps** (`vm.BootSteps`), read from the console connection (`DialConsole`, whose replay starts at boot). `WatchBoot` splits the output into lines and ends a step on a marker or a matching line; a marker for a later step ends the ones before it.
   - alpine: Kernel (until `… as init process`), System (until marker `network`), Network (until `ready`; its summary is the DHCP lease address).
   - docker: Kernel, System, Network (until `engine`), Engine (`docker-setup`, so the first-boot install, until `ready`; for the docker engine it then waits for dockerd's `/_ping` on `docker.sock`, up to 2 min).
   - kata: Kernel, System (until `Reached target kata-containers.target`; the rootfs is read-only, so no markers).

Markers are lines in the guest's inittab, `::sysinit:printf '\033]7777;monolith;NAME\007'`: an OSC sequence terminals ignore, so `vm attach` replays them invisibly. The quotes make busybox init run it through `sh`, whose builtin `printf` decodes the escapes (Alpine has no `/bin/printf`). Disks get them from guest layout 4 (`GuestLayoutBootSteps`), which alpine VMs now record too; older disks show only Kernel and their boot continues in the console. After the last step the rest of the connection's output (the motd, the prompt) goes to the terminal and the console relay takes over (`RelayConsole`), so the boot log isn't replayed twice. Ctrl+C before then (the terminal isn't raw yet) detaches and leaves the VM booting. If the daemon exits mid-boot the step fails with "the VM stopped". `ansi.Plain` cleans console lines for the window: escape sequences go, a `\r` keeps only what follows, and text between `ESC 7` and `ESC 8` (apk's progress bar) is dropped. A suspended VM shows a single Restore step.

### Kata

`vm/image_kata.go` fetches two single-layer OCI artifacts from Kata's CI cache on GHCR, pinned to the release tag `4.3.1-aarch64`: `ghcr.io/kata-containers/cached-artefacts/kernel` and `.../rootfs-image`. These are the per-component builds of that release (~65 MB together) rather than the 680 MB all-in-one `kata-static` release tarball. The client gets an anonymous pull token, reads the manifest, streams the zstd tarball while hashing it, and only moves files into `~/.monolith/kata/4.3.1/` once the blob matches the manifest digest. Bump `kataVersion` to update.

The rootfs image is an MBR disk: partition 1 is the ext4 root, partition 2 its dm-verity hash tree. `root_hash.txt` (Kata's `root_hash_base.txt`) supplies the root hash, salt and block sizes, from which the command line maps `/dev/dm-0` with `dm-mod.create=...` exactly as the Kata runtime does:

```
console=hvc0 dm-mod.create="dm-verity,,,ro,0 <sectors> verity 1 /dev/vda1 /dev/vda2 4096 4096 <blocks> 0 sha256 <hash> <salt>"
root=/dev/dm-0 rootflags=data=ordered,errors=remount-ro ro rootfstype=ext4 ip=dhcp
systemd.hostname=<name> systemd.unit=kata-containers.target agent.debug_console agent.log=warn
```

kata-agent's ttRPC API listens on vsock port 1024 inside the guest. monolith doesn't use it yet; it's the hook for running OCI containers in the guest.

### Alpine boot flow

1. `DefaultKernel()` — download Alpine ISO, extract `vmlinuz-virt` and `initramfs-virt`, decompress the EFI-stub kernel to raw ARM64 Image
2. `DefaultRootFS()` — download `alpine-minirootfs-3.21.6-aarch64.tar.gz`
3. `DefaultDisk(tarball, modloop, name)` — create 1 GiB sparse file at `vms/<name>/disk.img`, format ext4 (4096-byte blocks via go-diskfs), extract minirootfs tarball, write VM config files (inittab, passwd, shadow, group, motd, hostname, autologin, sudo, .profile, and `/etc/profile.d/monolith-prompt.sh` for the coloured prompt: green `user@host`, red for root, plain under `NO_COLOR` or `TERM=dumb`)
4. Boot VM with kernel args `console=hvc0 root=/dev/vda rootfstype=ext4 rw modules=squashfs,loop` using stock Alpine initramfs
5. Alpine Init loads virtio drivers, mounts `/dev/vda` as root, runs `switch_root`
6. Busybox init reads `/etc/inittab`, remounts root rw, auto-logs in as user `mono`

Alpine guest configuration:

- **User**: `mono` (uid 1000, gid 1000), member of `wheel` group
- **Autologin**: `getty -n -l /usr/local/bin/autologin` on hvc0 — no login prompt
- **sudo**: `/usr/local/bin/sudo` wrapper script using `su`. `sudo <cmd>` runs as root, `sudo -i` opens root shell.
- **Hostname**: set to the VM name (both `/etc/hostname` and `::sysinit:/bin/hostname <name>` in inittab)
- **MOTD**: shows VM name, Alpine version, user info, root access, disk info
- **Root password**: empty (allows `su` without password prompt)

### Docker host

`monolith docker` manages Docker host VMs: any VM with image `docker` and network mode `user` (default 2 vCPU / 2 GiB). `-n`/`--name` picks one (default `docker-lith-default`); commands refuse VMs with another image. `vm run --image docker` also works and defaults to user mode. It is Colima's design on monolith. Each VM has an **engine**, `engine` in `config.json` (empty = docker), chosen by `start --engine` when the VM is created and fixed afterwards because it's installed on the VM's disk; `start` refuses a different `--engine` for an existing VM. See [containerd engine](#containerd-engine) for the second one.

- **First boot**: `docker-setup` (sysinit, after DHCP) reads the engine from `/etc/monolith-engine` (written by the containerd overlay; absent = docker), mounts cgroup2, loads modules, runs `apk add` for the engine's packages if any is missing (docker: `docker socat e2fsprogs e2fsprogs-extra`), formats `/dev/vdb` if it has no ext4, mounts it on `/var/lib/docker` (containerd: see below), runs `resize2fs` on it (grows the filesystem after `--disk`; a no-op otherwise), and mounts the virtio-fs tag `users` (the Mac's `/Users`) at `/Users` so `-v ~/x:/x` resolves, plus (guest layout ≥ 5) tag `varfolders` (the Mac's `/private/var/folders`, where `$TMPDIR` and `mktemp -d` live) at `/var/folders` with `/private/var/folders` symlinked to it, as Docker Desktop, Colima and OrbStack do. File-change events are relayed only for `/Users` (temp dirs churn). About 20s with a warm Alpine cache; later boots take ~3s to a ready dockerd.
- **API**: `docker-serve relay` runs `socat TCP-LISTEN:2375,bind=192.168.127.2,range=192.168.127.1/32` → `/var/run/docker.sock`. The daemon (`vm/docker.go`) listens on `vms/docker/docker.sock` on the Mac and relays each connection through `UserNetwork.DialGuest(2375)`. `range=` admits only the user-mode gateway, so containers can't reach dockerd. vsock was tried first, but vz's `VirtioSocketConnection` couldn't half-close before v4.0.0 (no `CloseWrite`), which broke attach (output lost, and `docker run -i` never sees stdin EOF). v4.0.0 adds `CloseWrite`, so vsock is an option again; not yet revisited. socat runs with `-t 86400` because its default closes a connection 0.5s after either side half-closes.
- **Ports**: the daemon polls `GET /containers/json` every second and keeps a localhost forward for each published port: TCP through its own `127.0.0.1:<PublicPort>` listener relaying via `DialGuest`, UDP through gvisor-tap-vsock's port forwarder (`UserNetwork.ExposeUDP`, called in-process through its HTTP handler; it keeps a session per client address). Ports published on the guest's loopback (`-p 127.0.0.1:52093:6443`, as `kind` does) can't be dialed through the gateway, so their forward relays through `docker-serve loopback` (guest port 2381, gateway only): the daemon sends one request line (`<port>`, or `6 <port>` for `::1`) and `loopback-connect` validates it and `exec`s `socat STDIO TCP:127.0.0.1:<port>`. `portKey.Bind` tells the two kinds apart; UDP on loopback is reported as a failed forward (`!` in `docker list`). Other specific guest addresses are not forwarded. Forwards bind to localhost only; on macOS ports below 1024 listen on the wildcard address behind a loopback-only filter (`vm/portlisten.go`), since macOS refuses a specific-address bind there without root. `docker list` shows UDP ports as `53/udp`.
- **`host.docker.internal`** and `gateway.docker.internal` are static records in the user-mode network's DNS server (`net/usernet.go`) resolving to `192.168.127.254`, which is NATed to the Mac's `127.0.0.1`. Containers (and cluster pods) resolve through the VM's resolver (the gateway), so the names work everywhere, as with Docker Desktop.
- **Clean shutdown**: Virtualization.framework's stop request presses a virtual power button: the device tree's `gpio-keys` node is wired to GPIO line 6 of the PL061 controller. Alpine's virt kernel has the `gpio-pl061` module but no `gpio_keys`, so `docker-setup` loads `gpio-pl061` and `docker-serve power` waits on the line with `gpiomon` (libgpiod) and runs `poweroff`. init then runs `docker-serve shutdown` (`nerdctl stop -t 10` + containerd, or SIGTERM dockerd, which stops its containers) before killing everything and unmounting. Containers get SIGTERM and Postgres writes its shutdown checkpoint; a stop takes ~4–7s. `BootSpec.HandlesStop` (guest layout ≥ 2) raises the daemon's wait before forcing from 10s to 30s. Found while testing: packages installed right before a forced stop came back as 0-byte files, so `docker-setup` now syncs after `apk add`.
- **Rosetta** is opt-in: `start --rosetta` sets `rosetta: true` (changeable on a stopped VM with guest layout ≥ 2; `--rosetta=false` turns it off). It's off by default, like Colima's `--vz-rosetta`, so an amd64-only image fails with `exec format error` instead of silently running under emulation. `CheckRosetta` refuses when `vz.LinuxRosettaDirectoryShareAvailability()` says it isn't installed (`softwareupdate --install-rosetta`). The daemon adds a virtio-fs device with `vz.NewLinuxRosettaDirectoryShare()` (tag `rosetta`) and `monolith.rosetta=1`; `docker-setup` mounts it on `/mnt/rosetta` and registers `/mnt/rosetta/rosetta` in `binfmt_misc` for x86-64 ELF with flags `CF` (F: interpreter opened at registration, so it works inside containers). `docker run --platform linux/amd64` then runs x86-64 images. Save/restore works with the share attached. `docker-setup` also loads `autofs4` at boot: systemd in a kind node checks `/dev/autofs` once at startup, and without it never mounts binfmt_misc, so tools that read the node's `/proc/sys/fs/binfmt_misc` (upbox) see no Rosetta.
- **File-change events**: virtio-fs doesn't turn changes made on the Mac into inotify events in the guest, so watchers (hot reload, test runners) never fired. The daemon watches `/Users` with FSEvents (`github.com/fsnotify/fsevents`, file-level events, 100ms latency) and sends created/modified/renamed paths, one per line, over a persistent connection to guest port 2379 (gateway only), where `docker-serve touch-paths` runs `touch -c -r path path`: the times stay, and the guest raises `IN_ATTRIB`. Metadata-only events aren't forwarded and each path is muted for 2s after forwarding, so the guest's touch doesn't echo back; `~/.monolith` and `~/Library` are skipped. Removals aren't relayed.
- **Unshared bind sources fail loudly** (docker engine, not sandboxes): the `docker.sock` relay (`relayDockerAPI`, `vm/bindcheck.go`) reads each request instead of copying bytes blindly. For `POST /containers/create` it checks `HostConfig.Binds` and `--mount type=bind` sources, and answers 400 (`Error response from daemon: bind mount source … is not shared …`) without forwarding when a source exists on the Mac, isn't under a shared root (`/Users`, and `/var/folders` + `/private/var/folders` on layout ≥ 5), and isn't one of the guest's own paths (`/proc`, `/sys`, `/dev`, `/run`, `/var/run`, `/var/lib/docker`, `/lib/modules`, `/etc`, `/mnt/rosetta`). Without this the guest creates an empty directory and the container silently sees nothing. Paths missing on the Mac and named volumes pass. Responses are copied untouched; after an upgrade (attach, exec start) the connection is relayed raw with half-close, like `relay`. The containerd engine's `nerdctl` runs in the guest over SSH, so only the share applies there.
- **Data disk size**: `data.img` is a sparse file, so its size is a ceiling, not space used. New VMs get 20 GiB (`vm.DefaultDataDiskSize`; VMs created before `data_disk_size` existed have 64 GiB and keep it), or `docker start --disk N` (min 4 GiB). `Prepare` records the actual size in `config.json` (`data_disk_size`). `--disk` on an existing VM grows it: refused unless the VM is stopped (a paused VM's saved state expects the old size), refused when smaller than the disk, and refused below guest layout 6 (`GuestLayoutDiskResize`), whose guests don't run `resize2fs`. `Prepare` truncates `data.img` up, and `docker-setup` grows the mounted ext4 online on the next boot. `docker list` shows DATA as used/size.
- **Guest layout 2** (`vm.GuestLayout`) carries the power, shutdown, fsnotify and Rosetta pieces (`libgpiod` joins the packages). VMs created earlier keep working without them (forced stop after 10s, no Rosetta, no file events) and are refused `--rosetta`.
- **Contexts**: `start`/`resume` wait for `GET /_ping` (10 min timeout for slow first boots), then create or update the docker context `docker-<name>` (endpoint `unix://…/vms/<name>/docker.sock`) and `docker context use` it, which sets `currentContext` in `~/.docker/config.json` for all shells. `rm` deletes the context, switching to `default` first if it is current. They shell out to the `docker` CLI with `DOCKER_HOST`/`DOCKER_CONTEXT` removed from its environment; without the CLI on PATH, `start` just prints the socket. `start` warns when `DOCKER_HOST` is set, since it overrides contexts. `env` remains for scripts.
- **Several hosts**: `docker use <name>` (`cli/docker/use.go`) switches between them: it recreates the context if needed, runs `docker context use`, and reports (without booting) a host that isn't running; `--start` boots or resumes it first. `--name` and `use` complete host names. Each VM has its own private user-mode network (all use guest IP `192.168.127.2`), socket and context. Host ports are first come, first served: a port another VM already forwards is retried every poll, logged once, and reported with its bind error in the daemon's `status` reply (`ControlResponse.Ports`), which `docker list` shows as `8080!`.
- **Pause/resume** are `vm suspend`/restore: the whole VM, virtio-fs share and file-handle NIC included, saves and restores (snapshot ≈ guest memory in use, ~100 MB for an idle 2 GiB host; restore ~3s). Containers carry on mid-instruction. The user-mode network stack lives in the daemon, which exits on pause, so TCP connections open through it (a `docker logs -f`, a container's outbound connection) are dropped on resume. `start` on a paused VM resumes it; `stop` on one discards the snapshot (asks unless `--force`). Restoring needs the Mac unlocked (see Gotchas). Don't touch `disk.img`/`data.img` while paused.
- **Clock**: a restored guest's system clock is behind by the paused time; the RTC (pl031) follows the Mac's clock. `docker-serve clock` checks `/sys/class/rtc/rtc0/since_epoch` every 2s and runs `hwclock -s -u` when they differ by more than 2s. `resume` also waits (up to 10s) until dockerd's `/info` `SystemTime` is within 2s of the Mac's, so commands run right after it see the right time.
- **Port forwards** are re-created by the restored daemon's first poll, which runs immediately. The poll loop, the TCP/UDP forwards (including the loopback relay for `portKey.Bind` ports and `listenLocalTCP` for ports below 1024) and the clash bookkeeping are `portForwarder` (`vm/portfwd.go`), shared with clusters; `dockerServices` only supplies the list of ports (`publishScope` classifies their addresses).
- **No Kubernetes**: docker hosts used to run k3s (`start --kubernetes`); that moved to `monolith cluster`. A host whose `config.json` still has `kubernetes: true` boots without it: `start` clears `kubernetes`, `k3s_version` and `kube_port`, says once that it moved, and removes the old kubectl context `k3s-<name>` (`kubeconfig.RemoveContext`; `rm` does too). Its k3s state stays on the data disk until `rm`. Disks from then keep the old guest scripts, which idle without `monolith.k3s=1` on the command line (and reset containerd's CNI paths if k3s had changed them).
- Guest scripts are written into `disk.img` when it is created; after changing `embeddings/docker` or `embeddings/containerd`, recreate the VM (`docker rm --name <n>`), which also reinstalls the engine and discards images.

#### containerd engine

`start --engine containerd` builds the same VM with the `embeddings/containerd` overlay on top of `embeddings/docker`: its own inittab and motd, `/etc/monolith-engine`, `/etc/nerdctl/nerdctl.toml` (`cni_path = "/usr/libexec/cni"`, where Alpine puts the CNI plugins) and `/etc/ssh/monolith_sshd_config`. There is no Docker API, so no `docker.sock` and no docker context (`env` refuses; `list` shows `-`).

- **Guest**: first boot installs `containerd nerdctl cni-plugins buildkit buildctl iptables ip6tables openssh-server socat e2fsprogs e2fsprogs-extra` (~10s). The data disk is mounted on `/data`, with `/data/{containerd,nerdctl,buildkit}` bind-mounted onto `/var/lib/…`. init respawns `docker-serve containerd|buildkitd|sshd|ports|clock`; buildkitd runs with the containerd worker so `nerdctl build` uses containerd's image store.
- **Command channel**: `monolith docker nerdctl …` execs the Mac's `ssh` as root into the VM and runs `nerdctl` with the arguments shell-quoted (`-t` when stdin and stdout are terminals, so `-it`, exit codes, signals and stdin all behave). The connection goes `ssh -o ProxyCommand="nc -U vms/<name>/ssh.sock"` → daemon → `UserNetwork.DialGuest(22)`. Host keys aren't checked (local socket to the VM's own daemon; the key changes when the VM is recreated). This is the same approach as `colima nerdctl`.
- **SSH key**: `ensureSSHKey` (`vm/sshkey.go`) creates `vms/<name>/ssh_key{,.pub}` (ed25519) on first `Prepare`; the public key's base64 body goes on the kernel command line as `monolith.ssh_pubkey=…`, and `docker-setup` writes it to `/root/.ssh/authorized_keys` on every boot. sshd listens on `192.168.127.2:22` with `AllowUsers root@192.168.127.1`, key-only, and an iptables rule rejects port 22 from any other source, so containers can't reach it.
- **Ports**: `docker-serve ports` answers each connection to guest port 2377 (gateway only, via socat `range=`) with `nerdctl ps --format json`; the daemon polls it every second and parses the `Ports` column (`0.0.0.0:8080->80/tcp, …`; `parseNerdctlPorts`). nerdctl publishes with CNI's portmap plugin (iptables DNAT, no listening socket), which still applies to the forwarded connections because they arrive on eth0.
- **Readiness**: `start`/`resume` poll `nerdctl info` over ssh, then wait for the guest clock (`date +%s` over ssh) like the docker engine does through `/info`.
- Pause/resume, `/Users`, the clock loop, port clash reporting and `rm` work as for the docker engine.

### Clusters

`monolith cluster` (`cli/cluster`) is the way to get Kubernetes (docker hosts no longer run it): a VM with image `cluster` (`vm/image_cluster.go`, overlay `vm/embeddings/cluster`) that runs one k3s server on k3s's own bundled containerd. No Docker, nerdctl, BuildKit or sshd in the guest, and no flags beyond `--cpus`, `--memory`, `--k3s-version`, `--rosetta` and `--addons` (saved in `config.json`; the version and Rosetta only change while stopped). It is an ordinary VM otherwise: `vm attach|logs|list|rm` work on it. Not in `ValidImages`; only `cluster start` creates one. User-mode network only.

- **Guest**: `cluster-setup` (sysinit) installs `e2fsprogs libgpiod iptables ip6tables` on first boot (needs network), loads `vxlan` and friends, mounts the data disk on `/data` with `/var/lib/rancher` and `/var/lib/kubelet` bind-mounted from it, makes `/` rshared, and mounts the shares. `cluster-serve k3s` runs `k3s server --config=/etc/rancher/k3s/monolith.yaml --write-kubeconfig=/opt/monolith/out/kubeconfig` (the disable list comes from the addons share; older disks use `--disable=traefik`); `power`, `shutdown` (stop k3s, then the pods' shims) and `clock` are as in the docker host. Boot markers: network, setup, ready (steps Kernel, System, Network, Cluster).
- **k3s binary**: `ensureK3s` downloads `k3s-arm64` for the pinned version (`DefaultK3sVersion`, override with `--k3s-version`) from GitHub releases into `~/.monolith/k3s/<version>/k3s`, verified against the release's `sha256sum-arm64.txt`, so every cluster reuses one download.
- **Shares**: the k3s binary read-only (tag `k3s`, `~/.monolith/k3s/<version>/`) at `/opt/monolith/k3s`; `vms/<name>/kube/` read-write (tag `kube`) at `/opt/monolith/out`, where k3s writes its kubeconfig. The CLI reads it from `VMKubeconfigPath`; there is no control command or guest service for it.
- **API**: `clusterServices` (the daemon, `vm/cluster.go`) forwards `127.0.0.1:<kube_port>` to guest port 6443; `kube_port` is chosen once with `FreeLocalPort`, so several clusters coexist. k3s's serving certificate covers 127.0.0.1.
- **Service ports**: the daemon's `portForwarder` (as for docker hosts) polls every second for LoadBalancer ports (k3s's servicelb serves them on the node) and NodePorts, TCP and UDP (`parseKubeServicePorts`), and forwards each to the same port on localhost, first come first served across VMs. The list comes from `GET /api/v1/services` on the guest's API: the daemon parses the kubeconfig k3s wrote into the kube share (rebuilt when its mtime changes, i.e. each boot), and dials 6443 through `DialGuest` with the kubeconfig's CA and client certificate. Before k3s writes it, the poll fails and nothing is forwarded. The `status` reply carries them (`ControlResponse.Ports`); `cluster list` shows them in PORTS (`8080!` = couldn't bind).
- **use**: `cluster use <name>` (`cli/cluster/use.go`, alias `switch`) makes `cluster-<name>` current with `kubeconfig.Use`, noting the replaced context in `prev-context` as a merge does, without booting; a cluster that never started has no entries (`ErrNoContext`). `--start` boots or resumes it instead (start merges and selects the context). No name: prints the current cluster. `list -q` prints names; `--name` and `use` complete them.
- **start**: new VM or `start` on a stopped one deletes the stale kubeconfig file, `Prepare`s, spawns the daemon, then polls until the file exists, `/readyz` answers and the node is Ready (up to 10 min; ~10s on a warm cache), and merges the context. A suspended VM is resumed instead. `pause`/`resume`/`stop`/`rm` are as for the docker host.
- **kubeconfig** (`internal/kubeconfig`): context, cluster and user are all named `cluster-<name>` (`ContextName`; never a bare name, so a user's own context can't be replaced). The merge edits the first file in `$KUBECONFIG` (else `~/.kube/config`) as a generic YAML document, keeping fields it doesn't know. The file as it was is saved once as `<file>.monolith.bak` (later merges don't touch it), and the context that was current is noted in `vms/<name>/prev-context`; `rm` removes the entries and makes that context current again if it still exists, else clears `current-context`. A file without the entries is not rewritten.
- **Rosetta** (`start --rosetta`, `cfg.Rosetta`): as for the docker host, `Prepare` runs `CheckRosetta`, adds `monolith.rosetta=1` and sets `BootSpec.Rosetta`; `cluster-setup` mounts the share on `/mnt/rosetta` and registers it in `binfmt_misc` (flags `CF`) before k3s starts. Refused on a running or paused cluster (`start` checks before booting). Covered by `TestStartConfigRosetta`, `TestStartRefusesRosettaChangeWhileRunning` and, end to end, `TestClusterLoad`.
- **addons** (`cli/cluster/addons.go`, `vm/addons.go`, guest `cluster-addons`): optional components, on the model of minikube's addons. The catalog is embedded: `vm/embeddings/cluster/addons/<name>/addon.yaml` (name, description, maintainer, kind, `k3s` component, `default`, aliases, digest-pinned images, `requires`, `options` for `--set` (`{default, type}`, types `port`, `bool`, `string`, `hosts` (comma-separated host names), `size` (e.g. 10Gi): `checkOptions` validates and normalizes them and keeps an addon's ports distinct), a `note` template printed after enabling (`url` func, default ports left out), a `confirm` question for disabling, and `wait` deployments) plus `manifest.yaml.tmpl` (kind `manifest`) or `chart.tgz` + `values.yaml.tmpl` (kind `chart`, rendered as a `HelmChart` with `chartContent`, so only images are fetched). Kind `k3s` toggles a packaged k3s component through its disable list and, if it has a `manifest.yaml.tmpl`, configures it while enabled (Traefik: a `HelmChartConfig` named `traefik`, merged into k3s's bundled chart); kind `daemon` is host side only. Today's catalog is k3s's own: `metrics-server`, `local-path` (aliases `storage-provisioner`, `default-storageclass`) and `servicelb`, on by default, `registry` (kind `manifest`: registry:3 with a `local-path` PVC, a LoadBalancer on `port` with fixed cluster IP 10.43.0.50, `requires: [local-path]`, options `port`/`size`/`aliases`), and `traefik` (alias `ingress`), off by default, with options `http`/`https` (the LoadBalancer's exposed ports, 80/443; forwarded to localhost like any service) and `dashboard`. `enable` warns when a newly used port won't bind (`vm.CheckLocalPort`) and prints the note; `--set` alone on an enabled addon re-renders its manifest without a k3s restart. State is `cluster_addons` in `config.json` (absent = catalog default). `Prepare` renders the enabled set into `vms/<name>/addons/` (`k3s.yaml` with the `disable:` list, `manifests/<addon>.yaml`; temp file + rename, unchanged files untouched) and, from guest layout 8 (`GuestLayoutAddons`), shares it read-only (tag `addons`). Older clusters get no device (a new one would break restoring a paused snapshot) and are refused. `cluster-setup` mounts it on `/opt/monolith/addons` and runs `cluster-addons install` before k3s starts: `k3s.yaml` → `/etc/rancher/k3s/monolith.yaml`, which `cluster-serve k3s` passes as `--config` (without it, `--disable=traefik` as before), and manifests → `/var/lib/rancher/k3s/server/manifests/monolith-<addon>.yaml`. While running, `enable`/`disable` write the config, re-render, and send `sync` to `vms/<name>/addons.sock`; the daemon relays it to guest port 2383 (`ClusterAddonsPort`, `cluster-serve addons`: socat, gateway only). `cluster-addons` copies new/changed manifests, removes the objects of manifests gone from the share with k3s's kubectl (file moved out of k3s's sight first; k3s itself leaves them), copies a changed `k3s.yaml` and restarts k3s (`pkill`, init respawns it; pods keep running), then answers `ok`/`error …` (`parseAddonsReply`). The CLI waits for the node again and for each `wait` deployment to be ready (enabled) or gone (disabled), up to 5 min, then records the enabled set in `vms/<name>/addons-applied.json`; `addons list` marks addons that differ from it `(pending)`. `start` runs the same apply after the node is Ready (changes made while stopped; removes addons disabled meanwhile). Enabling resolves `requires`; disabling an addon another enabled one requires is refused; paused clusters are refused. Covered by `TestAddonCatalog`, `TestRenderAddons`, `TestSetAddonRules` and friends in `vm`, `cli/cluster/addons_test.go`, and, end to end, `TestClusterAddons`. Any addon can add a `registries.yaml.tmpl` (`mirrors:`, template func `list` splits comma-separated options); the enabled ones are merged (a mirror set twice is an error) into `registries.yaml` in the share, and `k3s.yaml` then gets `private-registry: /opt/monolith/addons/registries.yaml` plus the file's hash in its header, so a mirror change restarts k3s without guest changes. The registry addon maps `localhost:<port>` and each alias to `http://10.43.0.50:<port>`, so pods pull the names the Mac pushes. Guest layout 9 (`GuestLayoutAddonManifests`) fixes `cluster-addons`: layout 8's `install_manifests` returned the last `copy`'s status, which is false for a file already in place, so any sync after a boot with a manifest addon enabled failed ("copying manifests:") and skipped cleanup and restart. Addons with manifests set `min_layout: 9` (`AddonSupported`); older clusters are refused when enabling them (disabling always works).
- **load** (`cli/cluster/load.go`, `oci/load.go`, `oci/loadview.go`, `vm/load.go`): images into the node's containerd without a registry. Jobs come from the arguments, `-f FILE|-`, or piped stdin (`readImageList`: one per line, `#` comments; deduplicated by normalized name; tags only, `oci.LoadRef` refuses digests), plus `-i` archives. `-j N` (default 3) loads N images at once; each is a `LoadGroup` in `oci.LoadView`, which draws per-image blocks like `docker pull` (layers, a stage line with a bar, a `Waiting:` line) and prints each finished image once, folded, above the live area (`\033[J` redraw), so long lists don't outgrow the screen; off a terminal, one line per stage. Registry images: `oci.Resolve` (`remote.Get`; an index picks arm64, else amd64, `--platform` overrides; `choosePlatform`), refused when amd64 and the cluster has no Rosetta, layers fetched into the `container pull` blob cache by `Store.Fetch` (same downloader, `layerView` interface; concurrent fetches of one blob join through `singleflight`), then `Store.WriteTarball` streams a `docker save` tarball from the cache, relabelled with `oci.Relabel` (`mutate.ConfigFile`: `linux/arm64`, layers untouched) when amd64. The whole run holds `Store.SharedLock` (`LOCK_SH`), so `container pull`/`rmi` (exclusive; `rmi` prunes blobs no store image owns, which includes these) wait for it. `--from docker[:NAME]`: the docker engine host's `docker.sock` (`GET /images/{ref}/json` for the architecture, `GET /images/get` for the archive); arm64 streams straight through, amd64 is saved to a temp file and relabelled with `oci.RelabelArchive`. The CLI writes each tarball to `vms/<name>/load.sock` (`vm.LoadImage`: write, half-close, read the answer); the daemon relays it to guest port 2382 (`ClusterLoadPort`), where `cluster-serve load` runs `socat -t 86400 TCP-LISTEN:2382,range=192.168.127.1/32,fork EXEC:cluster-load` (gateway only, so pods can't load images; `-t` because socat's default closes 0.5s after the half-close, before a slow import answers). `cluster-load` runs `k3s ctr -n k8s.io images import -` and answers `ok` or `error <last lines>` (`parseLoadReply`), draining stdin on failure. The image keeps the name given (`RepoTags` is the reference as typed; containerd normalizes it), so pods find it; `:latest` images that aren't in a registry in that form get a note about `imagePullPolicy`. Needs guest layout 7 (`GuestLayoutImageLoad`; `socat` joins the first-boot packages). Covered by unit tests in `oci`, `vm` and `cli/cluster`, and, end to end, `TestClusterLoad` in `e2e/cluster_load_test.go` (registry, archive and docker-host images, each run in a pod).
- **amd64-only images must be relabelled** as `linux/arm64` (`crane mutate … --set-platform linux/arm64`), because containerd's CRI only pulls the node's platform, Rosetta or not. Tried on Alpine's containerd 2.0.0 and k3s's bundled 2.3.4: a pre-pull with `--platform linux/amd64` isn't seen by the CRI, and a second runtime handler with `runtime_platform = linux/amd64` plus a RuntimeClass and the alpha kubelet gate `RuntimeClassInImageCriApi` still fails with `no match for platform in manifest`. A relabelled image (config and manifest both say arm64, layers x86-64) passes the check and its binaries run under Rosetta: verified with amd64 Alpine and nginx (LoadBalancer on localhost), across pause/resume and a cold boot; ~1.4× native on a CPU-bound loop. Multi-arch images run natively.

### Sandboxes

`monolith sandbox` (docs/sandbox.md) runs a repo's commands in a lith. A sandbox is a docker image VM (docker engine, user-mode network) named `sbx-<slug>-<6 hex of sha256(repo path)>` with `sandbox` in `config.json`; created on first `activate`/`exec`, which take `--image/--network/--allow/--cpus/--memory/--rosetta` and save them.

- **Repo resolution** never runs `git` (an untrusted `.git/config` can execute commands): walk up for `.git`, else for a directory that already has a sandbox, else use cwd. Symlinks are resolved; `/` and `$HOME` are refused.
- **Files**: `Prepare` shares only the repo, read-only (virtio-fs tag `repo`), instead of `/Users`, and puts `monolith.sandbox=<base64 path>` on the kernel command line. `sandbox-mount` (guest, called by `docker-setup`) mounts the share at `/mnt/repo-lower` and an overlay at the repo's own path with upper/work in `/var/lib/docker/.monolith/sandbox` on the data disk. `sandbox-mount reset` discards the layer. The VM needs guest layout ≥ 3.
- **Mac edits under the overlay**: overlayfs caches the lower layer, so Mac edits showed truncated content (stale size) or `ESTALE` after editor-style rename saves. The daemon runs the FSEvents relay on the repo (all events, removals included) and the guest's `touch-paths` handler, in sandbox mode, drops dentry/inode caches (`echo 2 > drop_caches`, once per burst) instead of touching (a touch would copy the file into the upper layer and freeze it). Watchers in the sandbox therefore don't get inotify events for Mac edits.
- **Resume from disk**: a restored VM talks to a new virtio-fs server, so the lower dentries the overlay cached point at dead handles (`ESTALE`, or the repo looks empty). Plain virtio-fs revalidates by itself; overlayfs doesn't. `ensureRunning` drops the caches through the privileged helper right after restoring a suspended sandbox, before any command runs. Processes left running in the shell with a working directory inside the repo keep a stale one.
- **Shell**: a container `monolith-sandbox` (`--init`, hostname `lith`, `--network host` or `none`, the overlay bind-mounted at the same path, label `monolith.shell=<image>|<network>`; recreated when that changes) running `tail -f /dev/null`. `activate` runs `docker exec -it` with `/etc/monolith-sandbox.rc` (written by `shellRC` in `cli/sandbox/prompt.go` on every `prepare`; `deactivate` = exit) via `bash --rcfile` or `ENV=` for sh. The prompt is bold yellow text with the location relative to the repo (`lith:some-repo/src`, or `lith:/tmp` outside it), plus `⊘net` or `allow` when the network is restricted; colour only in bash and busybox ash, and not under `NO_COLOR` (forwarded from the Mac) or `TERM=dumb`. The CLI uses the Mac's `docker` with `DOCKER_HOST` set to the VM's `docker.sock` (never the user's context). Image: `--image`, else `.devcontainer/devcontainer.json` (`image`, or `build.dockerfile`/`context`, built with the Mac CLI uploading the context; both must stay inside the repo), else `debian:stable-slim`.
- **Network policy**: the user-mode network is created without host access for sandboxes (`NewUserNetwork(mac, false)`: no `192.168.127.254` NAT, no `*.docker.internal`). `firewall.go` installs chain `MONOLITH-SBX` through a helper container (`--privileged --pid=host --net=host --cgroupns=host alpine:3.21 nsenter -t 1 -m -n`): ESTABLISHED and DNS to the gateway return; `outbound` rejects private/CGNAT/link-local/multicast ranges (the Mac, the LAN, the user-mode subnet); `allow` returns only the resolved `--allow` IPs and ports and rejects the rest. It's jumped to from `OUTPUT -o eth0 -m cgroup --path docker` (container traffic only, so dockerd can still pull) and `FORWARD -o eth0`. Gotchas found: the nf_tables backend doesn't autoload `xt_cgroup` (`modprobe` first), the cgroup path resolves in the caller's cgroup namespace (hence `--cgroupns=host`), and `xt_cgroup` is rejected in FORWARD. The shell container lacks `CAP_NET_ADMIN`, so it can't change the rules; a container escape to VM root could.
- **Ports**: the daemon's port source for sandboxes is guest port 2380 (`docker-serve listening`, gateway only), which serves `/proc/net/tcp{,6}`; LISTEN sockets on all interfaces are forwarded to localhost (monolith's relays, 2375..2381, and 22 excluded). Loopback-only sockets aren't forwarded yet.
- **Sessions**: `activate`/`exec`/`diff`/`apply` register `vms/<name>/sessions/<pid>`; the last one out pauses the VM (`vm suspend`) if it wasn't running before (`activate` always pauses unless `--keep-running`). `reset` refuses while sessions are open.
- **diff/apply** (`layer.go`): deletions are found in the VM by listing, for every directory in the upper layer that exists in the lower, the lower entries missing from the merged view (covers whiteouts and opaque directories). Additions and modifications come from a tar of the upper layer streamed through the helper, compared on the Mac (size, exec bit, sha256; symlink targets). New directories are collapsed. `apply` writes via temp file + rename, refuses paths escaping the repo or crossing a symlinked directory on the Mac, skips symlinks pointing outside, and never deletes a path it also writes (or its parent).

### Containers

`monolith container` (docs/container.md) runs each container in its own VM, like Apple's container tool. A container is a VM with image `container` and a `container` section in `config.json` (image ref and ID, the process spec, stop signal, `attach`, `auto_remove`, `ports`); `vm list` shows it as `container (<image>)`.

- **Pull** (`oci/store.go`, `layers.go`, `progress.go`): layers download 8 at a time into the blob cache `images/blobs/sha256/<hex>` (compressed, digest-verified by go-containerregistry's reader before the rename), so re-pulls and images sharing base layers skip them ("Already exists (<image that has it>)"); conversion then reads the cached blobs (`cachedLayer` only implements `Uncompressed`, the one method `mutate.Extract` calls; gzip or zstd by magic) and reports bytes per layer and in total. Progress looks like `docker pull`: per-layer lines plus a conversion line, redrawn in place on a terminal (cursor up + `ESC[2K`, cut to the width before colouring; colours off with `NO_COLOR`/`TERM=dumb`), or one line per status change otherwise. Each image records its layer digests; `rmi` deletes blobs no image uses and reports the layers it kept for others. The store lock is held for the whole pull, so pulls of different images run one after another.
- **Images** (`oci/`): pulled for linux/arm64 and flattened (`mutate.Extract`, whiteouts applied) into `images/<config digest>/rootfs.img`, a sparse ext4 written with go-diskfs and sized to fit (`EstimateDiskSize`: 4× the compressed layers + 512 MiB, at least 1 GiB, doubled and retried if go-diskfs runs out of blocks or inodes). go-diskfs gaps, all worked around in `Convert`: no hard links (the target is read back and copied), no device nodes (skipped; devtmpfs provides /dev), no xattrs (dropped: file capabilities are lost), and writes into a directory reset the mode/owner of inodes written earlier, so all metadata is applied in a final pass. Its mkfs writes every inode table out, so zero 64 KiB runs are punched (`F_PUNCHHOLE`): alpine ends up ~14 MB on disk, node ~265 MB. Its reserved GDT blocks (resize_inode) are misplaced (`reserve_backup_gdb: reserved block … not at offset …`), so images are created without them (`WithFeatureReservedGDTBlocksForExpansion(false)`); the kernel then grows the filesystem online by converting it to meta_bg.
- **Disk**: `CreateContainer` APFS-clones the image disk to `vms/<name>/rootfs.img` (instant, copy-on-write) and extends the clone to `--disk` (default 8G, at least the image's filesystem size; sparse). At boot monolith-init compares `/sys/block/vda/size` with the superblock's block count and grows the mounted root with `EXT4_IOC_RESIZE_FS` (~ms, even to 100G). Writes persist across `start`, and `rm` deletes the clone.
- **Boot**: Kata's kernel (shared with the kata image), one initrd for all containers (`guestinit.Initrd`: just `/init` = monolith-init, cached as `container/initrd-<hash of the init>.img`), `/dev/vda` = the clone, user-mode network, vsock. Command line `console=hvc0 quiet loglevel=1 ip=dhcp rdinit=/init panic=-1`: the kernel configures eth0 by DHCP, so images need no client, and the init turns `/proc/net/pnp` into resolv.conf.
- **monolith-init** (`cmd/monolith-init`): mounts devtmpfs/proc in the initrd, the disk at /newroot plus proc, sys, dev, devpts, shm, mqueue, cgroup2; creates the /dev links runc makes (`/dev/stdout`, `stderr`, `stdin`, `fd`, `ptmx`); writes hostname, hosts, resolv.conf; moves into the disk (MS_MOVE + chroot). Then it serves the **Agent ttRPC API** (protobuf, `containerinit/agentpb/agent.proto`) on vsock 1025 via `mdlayher/vsock`; a setup failure is kept and reported by `Wait`. `Start(spec)` writes hostname/hosts/resolv.conf, resolves user/groups from the image's passwd/group (runc semantics), builds the env (PATH, HOME, HOSTNAME, TERM for -t), looks up the command (127 not found, 126 not executable, 125 init errors), sets RLIMIT_NOFILE 1048576, and runs it on `/dev/hvc0` (a terminal with -t, raw otherwise, stdin /dev/null without -t). A process that can't run "exits" at once with its code, so `Start` only fails if called twice. It reaps everything; `Signal` and `ResizeTTY` act on the process and hvc0; `Wait` blocks until the exit. When the main process exits the init kills the rest, remounts / read-only and waits (2s) for `Shutdown`, which the daemon sends once it has `Wait`'s reply, before powering off. Every failure becomes exit 125 and a normal power-off: a crash in PID 1 panics the kernel.
- **Daemon** (`containerAgent`, `vm/container_agent.go`): dials vsock 1025 after boot and makes a ttRPC client on the vz connection. It calls `Start` (with the spec from `config.json`) at once, or (with `attach`) when the first console client attaches, so a foreground run sees all output (30s cap); then `Wait`, then `Shutdown`. The exit is written to `exit.json` before the daemon's socket is removed (clients take the socket going away to mean the status is there). `stop` sends the image's STOPSIGNAL (Linux numbers via `LinuxSignal`), SIGKILL after the timeout, then forces the VM off; a VM that stops without a `Wait` reply records 137 if a stop was asked for, else 255. `CmdSignal` calls `Signal`; `CmdResize` also calls `ResizeTTY`. `TestContainerAgentProtocol` runs the client against a fake init over a pipe. Suspend to disk is refused for containers for now (vsock doesn't survive a restore). The console is always logged to `console.log`.
- **Prune** (`cli/container/prune.go`): `container prune` removes containers that aren't running, paused or suspended; `container image prune` removes untagged images, or with `-a` every image no container's `image_id` points at, through `Store.Remove` (which also drops unused layers). Sizes use `monolith.PrivateSize` (`getattrlist` `ATTR_CMNEXT_PRIVATESIZE`): an APFS clone's blocks it doesn't share, i.e. what deleting it gives back (`du` counts shared blocks). `Store.Reclaimable` estimates an image prune: private disk bytes plus layers only those images use. `vm prune` skips containers.
- **Ports** (`run -p`, `cli/container/ports.go`, `vm/container_ports.go`): `parsePublish` takes `CONTAINER`, `HOST:CONTAINER` and `127.0.0.1:HOST:CONTAINER`, each with `/tcp` (default) or `/udp`. Any other host address (`0.0.0.0` included) is refused rather than narrowed, since forwards listen only on the Mac's localhost; ranges aren't supported; a host port given twice for one protocol is refused. `-p 80` gets a free port (`FreeLocalPort`) chosen once by `run`. The list is saved as `ports` (`PublishedPort`: host, container, protocol), so `start` brings it back. `run` and `start` refuse a TCP host port that won't bind (`vm.CheckLocalPort`, same rules as the forward: below 1024 on the wildcard). The daemon runs the shared `portForwarder` (`startContainerPorts`) with a fixed port list (keys on the host side) and `guestPorts` mapping each key to the container port when they differ; TCP dials the guest port through `DialGuest`, UDP uses `ExposeUDP(host, container)`. The container's process runs on the VM's eth0, so there is no loopback relay: a process listening only on its own 127.0.0.1 isn't reachable, as with Docker. A port that loses a race for its host port is retried every second and shows `!`. `container ps` has a PORTS column in `docker ps` form (`127.0.0.1:8080->80/tcp`), with `!` from the running daemon's `status` reply.
- **CLI**: foreground runs attach with `AttachContainer`; `--rm` is removed by the CLI after reading the exit code, `-d --rm` by the daemon on exit. `-i` needs `-t` for now (the console can't signal end-of-file; stdin EOF with -t sends Ctrl+D).

### Per-VM identity

Each VM gets a MAC address (saved as `mac` in `config.json`) and a generic machine identifier (`vms/<name>/machine-identifier`) on first boot, reused on every later boot. Restoring a saved state requires both to match what it was saved with (a fresh random machine identifier made every restore fail with "invalid argument"); the stable MAC also keeps the VM's DHCP address stable.

## Cache Directory

```
~/.monolith/
  alpine/                  — shared Alpine assets (kernel, initrd, minirootfs)
    vmlinuz-virt
    initramfs-virt
    minirootfs.tar.gz
  k3s/v1.36.5+k3s1/k3s     — k3s binary, shared read-only into clusters
  images/                  — container images (oci): refs.json, <config digest>/{rootfs.img, image.json},
                             blobs/sha256/<hex> (layer cache, shared between images)
  container/initrd-<hash>.img — the container VMs' initrd (monolith-init), one per init build
  kata/4.3.1/              — shared Kata assets (read-only for VMs; container VMs use vmlinux)
    vmlinux
    rootfs.img
    root_hash.txt
  vms/                     — per-VM directories
    my-dev-box/
      disk.img             # alpine and docker only
      data.img             # docker only: /var/lib/docker (containerd engine: /data), sparse 64 GiB
      docker.sock          # docker engine only: dockerd API relay (docker context docker-<name>)
      ssh.sock             # containerd engine only: relay to the internal sshd, used by `docker nerdctl`
      ssh_key, ssh_key.pub # containerd engine only: key for the internal sshd
      config.json          # {"cpus":1,"memory":536870912,"network_mode":"nat","image":"alpine","mac":"..."}
      machine-identifier   # generic machine identifier, created on first boot
      state.json           # {"pid":12345,"mac":"...","started_at":..., "status":"running"}
      daemon.sock          # unix domain socket the per-VM daemon listens on
      daemon.log           # daemon stdout/stderr (consumed by `vm logs`)
    nginx-3f9a/            # a container
      rootfs.img           # APFS clone of the image disk
      console.log          # the container's output (`container logs`)
      exit.json            # {"code":0,"finished_at":...} after it exits
    lith-48271/
      disk.img
  networks/                — named networks
    my-net/
      config.json          # {"mode":"shared","subnet":"192.168.64.0/24"}
      pid                  # daemon PID
      launchd.plist        # launchd job for the daemon (label dev.monolith.network.<name>)
      daemon.log           # daemon stdout/stderr
```

- Delete `~/.monolith/alpine/` or `~/.monolith/kata/` to force re-download of shared assets.
- Delete `~/.monolith/vms/<name>/disk.img` to regenerate a VM's disk without re-downloading.
- Delete `~/.monolith/vms/<name>/` entirely to remove a VM (or use `monolith vm rm <name>`).
- Delete `~/.monolith/networks/<name>/` entirely to remove a network (or use `monolith network rm <name>`).

## Gotchas

- **Disks are attached with `DiskImageCachingModeCached` + `DiskImageSynchronizationModeFsync`** (`diskImageAttachment` in `vm/vmd.go`), as Lima does. With Virtualization.framework's default (automatic caching) Linux guests now and then read corrupt data from virtio disks ([UTM#4840](https://github.com/utmapp/UTM/issues/4840)). Here that showed as guest kernel panics on zeroed module code (`Oops - Undefined instruction`, `Code: 00000000`, in whatever module had just been read from the modloop: bridge, xt_nat, overlay), which reboot the guest without the daemon noticing. A repro of 10 cold cluster boots × 5 min of pod/service churn gave 4 panics with the default and 0 with Cached + Fsync; writes were as fast and cold reads 2–5× faster. vz only passes the modes through to Apple.
- Container VMs need monolith-init embedded: `make build` (or `make init`) cross-compiles it into `vm/guestinit/files/`. A bare `go build` produces a monolith whose `container run` fails with "built without monolith-init".
- First kata VM downloads ~65 MB from `ghcr.io`; first alpine VM downloads ~60 MB ISO + ~4 MB minirootfs from `dl-cdn.alpinelinux.org`. Later runs use the cache.
- `vm list` treats a directory as a VM if it has `config.json` or `disk.img` (`vm.Exists`); kata VMs have no `disk.img`.
- Only docker image VMs with guest layout ≥ 2 act on Virtualization.framework's stop request (see Docker host → Clean shutdown). For alpine, kata and older docker VMs `vm stop` ends in the forced stop after 10s (the CLI says so); data written just before can be lost.
- **Suspend/resume needs the Mac unlocked to restore.** Virtualization.framework encrypts the snapshot with a Secure Enclave key: saving only uses the public half and works on a locked Mac, but restoring decrypts with the private half, which AppleKeyStore refuses once the user keybag locks (shortly after the screen locks; `loginwindow` logs `lockKeybagForScreenLock`). VZ then fails with error 12 "permission denied" (the VZ XPC service logs `SecKeyCreateDecryptedDataWithParameters failed ... -25308`, AKS `-536870174`). This was the "intermittent" failure: it tracked whether the screen was locked, not rebuilds or code signing. `SpawnVMDaemon` refuses to restore while `keybagLocked()` and the daemon adds the same hint if the lock races it; the snapshot is kept, so unlock and run `vm resume` again. A restore also needs the persisted machine identifier and MAC (see Per-VM identity). `vm stop <name>` discards a snapshot.
- **k3s renames its process to `k3s-server`** (comm and argv), so `pkill -x k3s`/`pgrep -x k3s` match nothing. `cluster-serve shutdown` and `cluster-addons` use `k3s-server`; before that fix a clean stop never signalled k3s and an addon change never restarted it.
- `vmlinuz-virt` is an EFI stub — `decompressKernel()` in `vm/alpine_kernel.go` extracts the gzip-compressed raw ARM64 Image that `VZLinuxBootLoader` requires.
- go-diskfs `recalculateBlocksize()` always picks 1024-byte blocks regardless of disk size. We call `ext4.Create()` directly with `SectorsPerBlock: 8` (4096-byte blocks) to avoid a journal allocation bug.
- go-diskfs ext4 does not support hardlinks (`Link()` returns `ErrNotImplemented`). Tar hardlinks are handled by copying the target file's content.
- go-diskfs `OpenFile` with `O_CREATE|O_RDWR` does not truncate existing files. `configureVM` uses `Truncate()` after writing.
- Named network daemons and VMs must be the same build (CDHash peer requirement). Restart networks after rebuilding.
- On this dev machine, vmnet modes (nat, shared) have no outbound internet: DHCP and guest→host TCP to `192.168.64.1` work, but the Mac drops traffic it forwards for the guest (to the LAN router and beyond), and vmnet's DNS fails. IP forwarding is on; the likely cause is the CrowdStrike Falcon network filter. `user` mode avoids it because the daemon process opens the connections itself. Not a monolith bug.
- gvisor-tap-vsock v0.9.0 requires Go 1.26 (go.mod `go 1.26.0`). It logs through logrus at warn level; one "use of closed network connection" error at daemon exit is expected.
- No pre-commit hooks. Run `make lint test` before pushing; CI runs the same plus golangci-lint.
