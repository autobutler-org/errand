# Install errand on one Linux machine with k3s

This guide takes a Linux machine you own to a passing GitHub Actions job on it. It needs no cloud
account: the only outside services are GitHub and the public registries the images come from.

Jobs run beside a privileged Docker daemon, so **a job can take over the machine**. Use a machine
that does nothing else and holds nothing you would mind a job reading. Never let a pull request from
a fork run on it: the README's [Security](../README.md#security) section lists the GitHub settings to check
before the first job.

## 1. Check the machine

- A Linux distribution with systemd and cgroup v2, such as Ubuntu 24.04 or Debian 13.
  `stat -fc %T /sys/fs/cgroup` prints `cgroup2fs` when cgroup v2 is on.
- 8 CPUs and 32 GB of memory for the example values. [Sizing](#sizing) covers other machines.
- Disk for images and for each job's workspace and Docker layers. A starting point is 20 GB plus
  20 GB per runner, on an SSD.
- `sudo`, and outbound HTTPS. Nothing has to reach the machine from the internet.
- [Helm](https://helm.sh/docs/intro/install/).

If `ufw` or `firewalld` is on, let pods and services through as the
[k3s requirements](https://docs.k3s.io/installation/requirements) describe. For `ufw`:

```bash
sudo ufw allow from 10.42.0.0/16 to any   # pods
sudo ufw allow from 10.43.0.0/16 to any   # services
```

## 2. Install k3s

Write the configuration first, because k3s reads it when it starts:

```bash
sudo mkdir -p /etc/rancher/k3s
sudo tee /etc/rancher/k3s/config.yaml >/dev/null <<'EOF'
# Encrypts Secrets, including the GitHub App key, in k3s's database.
secrets-encryption: true
# errand takes no inbound traffic, so it needs no ingress or load balancer.
disable:
  - traefik
  - servicelb
# Kept back from pods, so busy jobs cannot starve k3s or SSH.
kubelet-arg:
  - system-reserved=cpu=1,memory=2Gi
EOF

curl -sfL https://get.k3s.io | sudo sh -
```

Give your own user access, then check that the node is `Ready`:

```bash
mkdir -p ~/.kube
sudo install -m 600 -o "$(id -u)" -g "$(id -g)" /etc/rancher/k3s/k3s.yaml ~/.kube/k3s.yaml
export KUBECONFIG=~/.kube/k3s.yaml   # add this to your shell profile too
kubectl get nodes
```

The version shown must be v1.34 or newer. errand sets CPU and memory limits on the whole runner pod,
and older versions leave that feature off, so jobs would run without limits.

## 3. Create the GitHub App

In your organization, open **Settings > Developer settings > GitHub Apps > New GitHub App**.

1. Give it any name and homepage URL, and clear **Webhook > Active**.
2. Under **Organization permissions**, set **Self-hosted runners** to **Read and write**.
3. Create the app and note the **App ID**.
4. Under **Private keys**, generate a key. The browser downloads a `.pem` file. Copy it to the machine.
5. Choose **Install App** and install it on the organization. The number at the end of the page's
   address, `.../settings/installations/<number>`, is the installation ID.

To register runners with a single repository instead, as a personal account must, give the app the
repository permission **Administration: Read and write** and use the repository's URL as `configUrl`.

## 4. Store the key as a Secret

```bash
kubectl create namespace errand
kubectl -n errand create secret generic github-app \
  --from-literal=github_app_id=<app id> \
  --from-literal=github_app_installation_id=<installation id> \
  --from-file=github_app_private_key=<downloaded .pem file>
```

Then delete the `.pem` file from the machine. GitHub can always issue another key.

This is an ordinary Kubernetes Secret, and errand needs nothing more. A secret manager such as
[Fob](https://github.com/autobutler-org/fob) can supply it instead, as long as it creates a Secret
with the same name and the same three keys. That is optional.

## 5. Install errand

```bash
curl -fsSLo values.yaml https://raw.githubusercontent.com/autobutler-org/errand/main/examples/k3s.yaml
```

Set `github.configUrl` in `values.yaml` to your organization. On an ARM machine, also set `arch` to
`arm64` and rename the label. If the machine is not 8 CPUs and 32 GB, read [Sizing](#sizing). Then:

```bash
helm upgrade --install errand oci://ghcr.io/autobutler-org/charts/errand \
  -n errand -f values.yaml
kubectl -n errand get pods --watch
```

Wait for three pods to be `Running`: `errand-controller-...`, a `...-listener`, and one
`errand-x64-...-runner-...`, which is the warm runner. The first runner takes longest because it
downloads the runner and Docker images.

## 6. Run a job

GitHub's Default runner group accepts private repositories only, so use one of those. Add
`.github/workflows/errand.yaml` to it and start the workflow from the **Actions** tab:

```yaml
name: errand
on: workflow_dispatch
permissions: {}
jobs:
  hello:
    runs-on: errand-x64
    steps:
      - run: nproc && free -h
      - run: docker run --rm hello-world
```

The job should start within seconds on the warm runner, and a new runner pod replaces it afterward.
`nproc` and `free` report the whole machine, although the pod is held to its limits.

To choose which repositories may use the machine, open the organization's
**Settings > Actions > Runner groups**.

## Sizing

ARC accepts `maxRunners` jobs per label whether or not the machine has room for them. If the maximum
is too high, jobs leave GitHub's queue and sit on pods that cannot be scheduled. If it fits, extra
jobs wait in GitHub and start as runners free up.

Add this up over **every** label:

```text
sum of maxRunners x cpu     <=  CPUs - 1.5
sum of maxRunners x memory  <=  GiB of memory - 3
```

The 1.5 CPUs and 3 GiB are the 1 CPU and 2 GiB that step 2 reserves for the system, plus room for
k3s's own pods and errand's controller, listeners and collector. Use the memory that `free -g`
reports, which is a little under what the machine was sold with.

With one label, `maxRunners` is the smaller of the two results, rounded down:

| Machine | `limits` per runner | By CPU | By memory | `maxRunners` |
|---|---|---|---|---|
| 4 CPUs, 16 GB (15 GiB) | 2500m, 8Gi | 2.5 / 2.5 = 1 | 12 / 8 = 1 | 1 |
| 8 CPUs, 32 GB (31 GiB) | 3000m, 10Gi | 6.5 / 3 = 2 | 28 / 10 = 2 | 2 (the example) |
| 16 CPUs, 64 GB (62 GiB) | 3000m, 10Gi | 14.5 / 3 = 4 | 59 / 10 = 5 | 4 |
| 32 CPUs, 128 GB (125 GiB) | 3000m, 10Gi | 30.5 / 3 = 10 | 122 / 10 = 12 | 10 |

A second label shares the same budget. On the 16-CPU machine, two `x64` runners (6 CPUs, 20Gi) leave
8.5 CPUs and 39Gi, enough for one `x64-large` with 8 CPUs and 24Gi.

Check the result against what Kubernetes sees. Runners should never be `Pending` for lack of CPU or memory:

```bash
kubectl describe node | grep -A 8 -E '^(Allocatable|Allocated resources):'
```

**`minRunners`** is how many idle runners wait for work, up to `maxRunners` in total. An idle runner
holds its full CPU and memory request, so with several labels keep warm only the ones people wait
for. With one label on a machine that does nothing else, `minRunners` can equal `maxRunners`: no
other pod needs the room, and every job finds a warm runner.

## Upkeep

- **Upgrade errand at least monthly** by running the `helm upgrade` command again. GitHub stops
  sending jobs to a runner more than 63 days behind.
- **Upgrade k3s** by running its install command again. This restarts k3s, so pick a quiet time.
- **Replace the key** by generating a new one, then deleting and creating the Secret again.
- **Metrics:** set `telemetry.enabled` to `true` and `telemetry.otlp.endpoint` to any OTLP/HTTP
  endpoint, including one on your own network. The [README](../README.md#telemetry) lists the queries.
- **Remove everything:** the first command lets the controller unregister the runners from GitHub, so
  wait until the runner and listener pods are gone before the second.

  ```bash
  helm upgrade errand oci://ghcr.io/autobutler-org/charts/errand -n errand -f values.yaml --set-json 'runners=[]'
  sudo /usr/local/bin/k3s-uninstall.sh   # deletes the cluster and all its data
  ```

## When something is wrong

| Symptom | Look at |
|---|---|
| No listener pod | `kubectl -n errand logs deploy/errand-controller`. A wrong App ID, installation ID, key or permission shows up here, and so does a runner group that does not exist. |
| Runner pod is `Pending` | `kubectl -n errand describe pod <name>`. `Insufficient cpu` or `memory` means the maximum is too high; a node selector mismatch means `arch` is wrong. |
| Job stays queued with an idle runner | `runs-on` must be `errand-<label>`, and the runner group must allow the repository. |
| Pods are `Evicted` | The disk is full. Add space or lower `maxRunners`. |
| Jobs cannot reach a private address | Chart releases after 0.2.0 install a [network policy](../README.md#network-policy), which k3s enforces. It blocks private addresses, your own network included. Allow the ones jobs need in `networkPolicy.egress`. |
| Pods cannot reach GitHub | The firewall rules in step 1. |

## When Talos is a better choice

[Talos Linux](https://docs.siderolabs.com/talos/latest/overview/what-is-talos) is an operating system
that only runs Kubernetes. It has no shell, no SSH and no package manager, and is managed through an
API from another computer. It needs no cloud account either, and the same errand chart runs on it.

| | k3s on Linux | Talos |
|---|---|---|
| Install | One command on a machine you already have | Boot its image; it takes over the disk |
| Operating system updates | Yours to do, separate from k3s | One image, replaced as a whole, with rollback |
| Configuration | Files on the machine, which can drift | One declarative file per machine, kept in git |
| Debugging | SSH and the usual Linux tools | `talosctl` and `kubectl` only |
| Other uses of the machine | Possible | None outside Kubernetes |

Choose **k3s** for a first machine, for one that already runs Linux, or when you want to log in and look around.

Choose **Talos** when at least one of these holds:

- You run several machines, or expect to, and want them identical and rebuilt from files.
- Nobody should be patching a general-purpose Linux system by hand.
- You want as little as possible on the host: no SSH, no shell, and a read-only system.

Talos does not make untrusted jobs safe. A privileged job can still take over the node, so the
warning at the top applies there as well.

Four things differ from this guide on a single Talos machine:

- [Let workloads run on the control plane node](https://docs.siderolabs.com/talos/latest/deploy-and-manage-workloads/workloads-on-controlplane),
  or no runner can be scheduled. The setting depends on the Talos version.
- Talos [blocks privileged pods by default](https://docs.siderolabs.com/kubernetes-guides/security/pod-security).
  Allow them in errand's namespace:
  `kubectl label namespace errand pod-security.kubernetes.io/enforce=privileged`.
- Check that the cluster's network plugin enforces network policies. Without that, errand's policy does nothing.
- Reserve system CPU and memory with `systemReserved` under `config` in the
  [`KubeletConfig`](https://docs.siderolabs.com/talos/latest/reference/configuration/kubernetes/kubeletconfig)
  document (before Talos 1.14, under `machine.kubelet.extraConfig`), and leave
  `telemetry.kubeletInsecureSkipVerify` at the chart's default, `true`.
