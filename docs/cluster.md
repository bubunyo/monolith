# Clusters

`monolith cluster` runs a single-node [k3s](https://k3s.io) Kubernetes cluster
in a VM and points `kubectl` at it.

```bash
monolith cluster start              # seconds once k3s and Alpine are cached; the first run downloads them
kubectl get nodes                   # context cluster-default is now current
kubectl create deployment web --image=nginx
kubectl expose deployment web --type=LoadBalancer --port=8080 --target-port=80
curl localhost:8080                 # services are forwarded to localhost
monolith cluster use other          # switch kubectl to another cluster
monolith cluster pause              # whole VM to disk, pods and all
monolith cluster resume
monolith cluster stop               # state stays on the cluster's data disk
monolith cluster rm                 # delete it; your previous kubectl context comes back
```

The VM is an ordinary monolith VM: `monolith vm attach cluster-default` opens
its console (Ctrl+] then q to detach), and `monolith vm logs` shows its daemon
log. k3s's own log is `/var/log/k3s.log` in the VM.

## Commands

| Command | |
|---|---|
| `cluster start` | Create and boot the cluster, or resume a paused one. Waits until the node is Ready, merges the context into your kubeconfig and makes it current. |
| `cluster use [name]` | Make the cluster's context current without booting it (`--start` boots or resumes it first). With no name, print the current cluster. |
| `cluster pause` / `resume` | Save the VM's memory and devices to disk and stop it; restore it exactly. Needs the Mac unlocked to resume. |
| `cluster stop` | Stop the VM. On a paused cluster it discards the saved state (after asking, unless `--force`). |
| `cluster kubeconfig` | Print a standalone kubeconfig, for `KUBECONFIG=<file>` in scripts. |
| `cluster list` | State, k3s version, context (`*` = current), CPUs, memory, data disk use, API address and forwarded service ports. `-q` prints only names. |
| `cluster load IMAGE...` | Load images into the node without a registry, see [Loading images](#loading-images). |
| `cluster addons` | List, enable and disable optional components, see [Addons](#addons). |
| `cluster rm` | Delete the VM and its context. |

Every command except `list` and `use` takes `-n`/`--name` (default `cluster-default`), so
several clusters can run at once. `start` also takes `--cpus` (default 2),
`--memory` (default 4G), `--k3s-version`, `--rosetta` (see
[amd64 images](#amd64-images-rosetta)) and `--addons` (see [Addons](#addons));
they are saved for later starts, and
the k3s version and Rosetta only change while the cluster is stopped.

## Your kubeconfig

`start` merges the cluster, user and context `cluster-<name>` into the first
file in `$KUBECONFIG`, else `~/.kube/config`, and makes the context current.
Everything else in the file is kept as it is. The name always starts with
`cluster-`, so a cluster never replaces a context of yours.

- The file as it was before the first merge is kept as `<file>.monolith.bak`.
  Later starts leave that backup alone.
- `rm` removes the entries. If the cluster's context was current, the one that
  was current before becomes current again (if it still exists).
- The API is on `127.0.0.1` at a port chosen once per cluster, shown by
  `cluster list`.
- `cluster use <name>` switches between clusters; the context it replaces is
  remembered the same way, for `rm`.

## Services on localhost

LoadBalancer services and NodePorts (TCP and UDP) are forwarded to the same
port on `127.0.0.1`, as a Docker host does for `docker run -p`:

```bash
kubectl expose deployment web --type=LoadBalancer --port=8080 --target-port=80
curl localhost:8080
```

The forwards follow the services within a second. A port that another cluster
or Docker host already holds isn't forwarded; `cluster list` shows it with a
`!` (e.g. `8080!`) until it frees up. ClusterIP services stay inside the
cluster; use `kubectl port-forward` for those. Ports below 1024 work without
sudo. For routing by hostname on one port, enable [Ingress](#ingress-traefik).

## Loading images

`cluster load` puts images straight into the node's containerd, so pods that
use the same name run them without a registry:

```bash
monolith cluster load nginx:1.27 redis:7 vendor/app:1.2
monolith cluster load -f images.txt               # one image per line
cat images.txt | monolith cluster load            # the list on stdin
monolith cluster load --from docker myapp:dev     # from a monolith docker host
docker save myapp:dev | monolith cluster load -i -
```

- **Lists:** images come from the arguments, `-f FILE` (`-f -` for stdin), or
  stdin when it's piped and nothing else is given. Blank lines and `#` comments
  are skipped, and duplicates are loaded once.
- **Concurrency:** `-j N` loads N images at once (default 3). Layers download
  into the same cache as `container pull` (`~/.monolith/images/blobs`), so a
  layer shared between images, or loaded before, downloads once.
- **Progress:** like `docker pull`, with a block per image (its layers and the
  load into the cluster) and a line for the ones waiting. Finished images fold
  to one line. Off a terminal, each image prints a line per step.
- **Platform:** the arm64 variant when there is one, otherwise linux/amd64,
  relabelled to run through Rosetta ([below](#amd64-images-rosetta)).
  `--platform linux/arm64|linux/amd64` picks one.
- **From a docker host:** `--from docker` (or `docker:NAME`; default
  `docker-lith-default`) exports images from a running monolith docker host,
  e.g. ones built with `docker build` there. The image travels through the Mac
  between the two VMs' sockets; it never touches the network. containerd-engine
  hosts aren't supported yet.
- **Archives:** `-i FILE` (or `-i -`) loads a `docker save` archive as it is,
  without relabelling.
- **Names:** an image is loaded under the name you give, so `nginx:1.27` in a
  pod spec finds it. Kubernetes pulls `:latest` images again unless the pod sets
  `imagePullPolicy: IfNotPresent` or `Never`; `load` warns when that would fail
  (amd64 or docker-host images, which aren't in a registry in that form).
  Loading by digest isn't supported.
- One failed image doesn't stop the others; the summary lists the failures and
  the exit status is 1. Clusters created before `cluster load` existed need to
  be recreated (its guest service is set up when the cluster is created).

## amd64 images (Rosetta)

`cluster start --rosetta` lets pods run x86-64 (amd64) binaries through Rosetta.
It needs Rosetta on the Mac (`softwareupdate --install-rosetta`).

The node still only pulls images labelled for its own platform (arm64), so an
amd64-only image fails with `no match for platform in manifest` even with
Rosetta. `cluster load` takes care of it: an image with no arm64 variant is
relabelled as arm64 (its layers, and the x86-64 binaries in them, are
unchanged) and Rosetta runs it. Without `--rosetta`, `load` refuses such
images.

To run one from a registry instead, relabel and push it yourself, e.g. with
[crane](https://github.com/google/go-containerregistry/tree/main/cmd/crane):

```bash
crane mutate vendor/app@$(crane digest --platform linux/amd64 vendor/app:1.2) \
  --set-platform linux/arm64 -t registry.example.com/vendor/app:1.2-rosetta
```

Multi-arch images run natively. Expect amd64 code to run slower than native
(around 1.4× in a CPU-bound test), and programs that need CPU features Rosetta
doesn't provide (such as AVX-512) won't run.

## Addons

Optional components, like minikube's addons:

```bash
monolith cluster addons                       # what's available and what's on
monolith cluster addons disable metrics-server
monolith cluster addons enable metrics-server
monolith cluster start --addons local-path    # enable at start (saved)
monolith cluster addons enable traefik --set http=8088 --set https=8443   # options are saved
```

| Addon | On by default | |
|---|---|---|
| `metrics-server` | yes | Resource metrics for `kubectl top` and autoscaling. |
| `local-path` | yes | Dynamic PersistentVolumes on the cluster's data disk; the default StorageClass. Also answers to `storage-provisioner` and `default-storageclass`. |
| `servicelb` | yes | Serves LoadBalancer services on the node, which monolith forwards to localhost. |
| `registry` | no | Image registry on `localhost:5000`, see [Registry](#registry). Options: `port` (5000), `size` (10Gi), `aliases`. |
| `traefik` | no | Ingress controller on localhost, see [Ingress](#ingress-traefik). Also answers to `ingress`. Options: `http` (80), `https` (443), `dashboard` (false). |

All but `registry` ship with k3s; turning one off frees its memory. On a running
cluster a change applies at once: k3s restarts (the API is away for a few
seconds; pods keep running) and the command waits until the addon is up or
gone. On a stopped cluster the change is saved and `addons list` shows it as
`(pending)` until the next `start`. Paused clusters refuse changes, and
clusters created before addon support need recreating. `enable` with only
`--set` changes a running addon's options in place.

### Ingress (Traefik)

```bash
monolith cluster addons enable ingress        # Traefik on localhost:80 and :443
kubectl create deployment web --image=nginx:alpine
kubectl expose deployment web --port=80
kubectl create ingress web --rule='web.localhost/*=web:80'
curl http://web.localhost
```

Traefik is the default IngressClass, so plain `Ingress` objects work, and so
do Traefik's own `IngressRoute` and `Middleware`. Browsers and curl send any
`*.localhost` name to 127.0.0.1, so hostnames need no DNS setup. HTTPS uses
Traefik's self-signed certificate until you give an Ingress a TLS secret.

Its ports are forwarded like any LoadBalancer service, so they must be free
on the Mac: if another cluster or a local web server holds 80, `enable` warns
and `cluster list` shows `80!`. Pick other ports with
`--set http=8088 --set https=8443` (then `http://web.localhost:8088`); on a
running cluster that changes them without a restart. `--set dashboard=true`
serves Traefik's dashboard on the http port at `/dashboard/`.

### Registry

```bash
monolith cluster addons enable registry
crane copy alpine:3.21 localhost:5000/me/alpine:dev --insecure
kubectl run a --image=localhost:5000/me/alpine:dev -- sleep 3600
```

A [registry:3](https://distribution.github.io/distribution/) in the
cluster, on `localhost:5000` from the Mac. Pods pull the same names the Mac
pushes: the node's containerd sends `localhost:5000` to the registry
(a `registries.yaml` mirror). Images live on a PersistentVolume on the data
disk (`--set size=20Gi`; it needs `local-path`, which enabling turns on), so
they survive `stop`/`start`; disabling the addon deletes them.

`--set port=5001` moves it (then use `localhost:5001/...` on both sides; on
Macs with AirPlay Receiver on, 5000 may be taken). `--set
aliases=registry.local` lets pods use other names for it too, e.g. for
manifests that name a registry you don't want to edit. Push from the Mac with
`crane`, `skopeo` or `docker buildx` on the Mac; a monolith docker host's
`localhost` is the VM, not the Mac, so `docker push localhost:5000/...`
through it doesn't reach the registry. [`cluster load`](#loading-images)
needs no registry at all.

## What's inside

Alpine with k3s running on its own bundled containerd; no Docker. The VM uses
user-mode networking, so image pulls work wherever the Mac is online. The k3s
binary is downloaded once to `~/.monolith/k3s/<version>/` and shared read-only
into the VM, so the first start of a new version needs internet. Images, the
datastore and pods live on a sparse 64 GiB data disk.

## Limits

- **amd64-only images need relabelling.** Pods can't pull images that only
  exist for amd64: containerd's CRI pulls the node's platform (arm64). With
  `--rosetta`, `cluster load` relabels and loads them, see
  [amd64 images](#amd64-images-rosetta).
- A cluster can't be created with `monolith vm run`; `cluster start` creates it.
