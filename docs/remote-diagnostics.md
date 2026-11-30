# Child-cluster commands and host connections

Open **子集群 → kubectl** on the target cluster’s row, choose an authorized namespace and enter a command. Use **主机连接** on the same row to open an individual machine. In **发布记录**, a failed Helm release has a direct link to its child cluster and target namespace. The release view selects Pods labelled `app.kubernetes.io/instance=<Helm release name>`, then looks up events by Pod UID. Charts that omit this label, render failures before Pod creation, and atomic rollbacks can all leave the list empty. The command box can still query the authorized namespace. Log reads are explicit and support a selected container and its previous instance.

```text
kubectl get pods
kubectl -n demo-apps get pod web-0
kubectl get events
kubectl logs web-0 -c web --tail=100 --previous
```

The backend translates these commands into namespaced Kubernetes GET requests. A list returns up to 100 objects. Log requests default to 200 lines and support up to 500 lines and 64 KiB. The page identifies partial results. Requests are scoped to one cluster and namespace at a time. The terminal reads the target and its authorized namespaces on entry and runs a command when you submit it.

## Enable in a development installation

Use the chart and image built from this revision. Remote diagnostics is disabled by default.

1. For Kubernetes commands, configure an active Clusternet `SocketConnection` between Hub and Agent and a verified HTTPS connection from the dashboard to the parent. The child must report an HTTPS API address. The registered UUID is the value of `ManagedCluster.spec.clusterId`. The implementation uses the `proxies.clusternet.io/v1alpha1` socket API available in Clusternet v0.14.0 and v0.18.1. [Clusternet proxy documentation](https://clusternet.io/docs/tutorials/cluster-management/visiting-child-clusters-with-rbac/construct-a-dedicated-kubeconfig/)
2. For each child that needs Kubernetes commands, provision a dedicated read-only identity. In each authorized child namespace, bind its ServiceAccount to a Role with the rules below. All authorized readers of the same child namespace share the child identity’s log permission. Omit the log rule in namespaces where readers should only inspect status and events. Keep child credentials on the server.
3. Create a Secret **in the dashboard namespace** with two keys. `targets.json` contains the configuration illustrated below. `gateway-key` contains a randomly generated single-line shared key of at least 32 bytes. Each reader name must exactly match an identity asserted by your gateway.
4. At your authenticated reverse proxy, strip incoming `X-Diagnostics-User` and `X-Diagnostics-Gateway-Key`. For requests under `<basePath>/api/remote-diagnostics/`, set those headers to the authenticated user's name and the shared key. The gateway supplies the headers on the upstream hop and preserves the public Host header for the same-origin check. Protect that hop using TLS or a private loopback connection, and restrict network access to the backend. The browser only sends same-origin JSON. No gateway identity or invalid key returns HTTP 401, and an unauthorized namespace returns HTTP 403.
5. Set the chart values below. With `rbac.create=true` and `remoteDiagnostics.proxyRBAC=true`, the chart grants the dashboard ServiceAccount impersonation of the Clusternet proxy user and its token extra. The upstream proxy user `clusternet` must already have `get` on `proxies.clusternet.io/sockets/proxy` for the intended cluster IDs. When managing RBAC yourself, use the same two parent-side rules from the rendered chart. Restart the dashboard after replacing the mounted Secret or changing its reader policy. Rotate child credentials before expiry.

### Child Role rules

```yaml
rules:
  - apiGroups: [""]
    resources: ["pods", "events"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods/log"]
    verbs: ["get"]
```

### Example targets.json

```json
{
  "clusters": {
    "11111111-2222-4333-8444-555555555555": {
      "token": "<dedicated child read-only token>",
      "readers": {
        "support@example.org": ["demo-apps"],
        "oncall@example.org": ["demo-apps", "demo-system"]
      },
      "hosts": [
        {
          "name": "worker-01",
          "sshHost": "worker-01.example.invalid",
          "sshPort": 2222,
          "sshUser": "oncall",
          "readers": ["oncall@example.org"]
        },
        {
          "name": "control-plane",
          "webUrl": "https://bastion.example.invalid/assets/control-plane",
          "readers": ["oncall@example.org"]
        }
      ]
    }
  }
}
```

### Chart values

```yaml
remoteDiagnostics:
  enabled: true
  existingSecret: dashboard-remote-readers
```

For a local dashboard process, set `REMOTE_DIAGNOSTICS_CONFIG` to the JSON file and `REMOTE_DIAGNOSTICS_GATEWAY_KEY_FILE` to the shared-key file. The authentication requirement is the same. The dashboard logs the user, cluster, namespace, operation and outcome. Keep the shared key, child token, logs and request/response bodies out of gateway logs. In particular, protect or redact the Clusternet token in parent API audit records (`impersonatedUser.extra`) and proxy headers. A disconnected Agent and missing parent/child RBAC produce errors in the page. There is no automatic fallback to a deployment credential.

## Connecting to a node

A local [browser SSH walkthrough](../hack/ssh-terminal-demo/README.md) exercises password login and commands against two simulated nodes. Start its dedicated loopback demo to try it.

Under **子集群 → 主机连接**, select a node and open the configured SSH client or an HTTPS asset page on your existing bastion. You can also copy the SSH command into a terminal. The operator’s workstation must be able to reach the SSH destination, directly or over its VPN. For nodes reachable only through a bastion, configure its asset URL. Node login, host-key verification, MFA and session recording use the policies of the SSH client or bastion. For these two links the dashboard does not handle SSH keys or passwords. [OpenSSH client](https://man.openbsd.org/ssh)

Configure one `hosts` entry per node under its registered cluster UUID. Each entry has an independent list of readers. Provide `sshHost` (DNS, IPv4 or unbracketed IPv6), optionally `sshUser` and `sshPort` (default 22), or `webUrl`, or both. Portal URLs are stable HTTPS asset links without embedded credentials, query strings or fragments. Grant access to the asset on the bastion itself. Restart the dashboard after updating the mounted directory.

For **host connections only**, omit the cluster-level `token` and `readers`, keep the per-host readers and set `remoteDiagnostics.proxyRBAC: false` along with `remoteDiagnostics.enabled: true`. The list requires the authenticated gateway headers. It remains available while the child Agent is offline. Remove or update the directory entry if a node is reassigned.

## Web terminal on child nodes

With the node terminal enabled, **子集群 → 主机连接** lists the nodes of the selected child cluster. Choose **网页终端** on a node and enter that node’s SSH user name and password. The page becomes an interactive terminal on the node. Typing `exit`, choosing **退出登录**, opening another node or leaving the page ends the session. A session also ends after 15 minutes without keyboard input, and after 8 hours in any case.

### How a node is reached

The dashboard takes the route of a `kubectl clusternet port-forward` script, so the node needs no address that is reachable from outside its site:

1. It confirms that the child is registered and online, then reads `token` from the Secret `child-cluster-deployer` in the child’s namespace on the parent.
2. With that token it asks the child, through the Hub’s socket proxy, for its nodes and running Pods.
3. On the selected node it takes a running Pod with `hostNetwork: true` and opens a port forward to port 22 through it. Such a Pod shares the node’s network namespace, so the forward ends at the node’s own SSH service. When several Pods qualify it uses any one of them.
4. It runs SSH over that stream and submits the password.

A node without a running host-network Pod has no terminal, and its row says what is missing. An ingress controller that runs as a host-network DaemonSet already qualifies. To make every child qualify, run its Clusternet agent on the host network. The current upstream `clusternet-agent` chart has a `hostNetwork` value for this (check the chart version you install):

```sh
helm upgrade clusternet-agent clusternet/clusternet-agent -n clusternet-system --reuse-values --set hostNetwork=true
```

The agent then listens on the node’s own ports. The chart’s default arguments include the predictor port 8080 (`extraArgs.predictor-port`), so pick a port that is free on your nodes, and try the change on one non-production child first.

### Enable it

Run locally, the dashboard serves node terminals to the browser on the same machine. Start it with your kubeconfig and `ENABLE_NODE_TERMINAL=true`. It then listens on a loopback address and accepts these requests only for a loopback host name and from its own page. No gateway is needed. Without a [login](../README.md#login) to the dashboard itself, anyone who can open that loopback port on the machine can list nodes and reach the SSH login of a node, so set `DASHBOARD_USERNAME` and `DASHBOARD_PASSWORD` as well, or use this mode on a workstation you do not share. Your kubeconfig identity must be able to read the deployer Secrets and to impersonate the user `clusternet` with a `clusternet-token` extra, which is what a `kubectl clusternet` script already requires.

```sh
ENABLE_NODE_TERMINAL=true KUBE_CONTEXT=<parent context> STATIC_DIR=web/dist go run ./cmd/clusternet-dashboard
```

In a cluster, the node terminal needs to know who is asking. The simplest way is the dashboard's own login: whoever signs in with that account may open terminals, and the log records the account name.

```yaml
auth:
  username: admin
  password: "<at least 8 characters>"
nodeTerminal:
  enabled: true
```

Where operators need identities of their own, use the authenticated gateway described above and list the gateway identities that may use the terminal. With a gateway key the list decides, also when a login is configured:

```yaml
nodeTerminal:
  enabled: true
  operators: ["oncall@example.org"]
  gatewayKeySecret: dashboard-gateway   # holds gateway-key; not needed when remoteDiagnostics is enabled
```

With `rbac.create=true` the chart adds two permissions for the dashboard ServiceAccount on the parent: `get` on Secrets named `child-cluster-deployer`, and impersonation of the user `clusternet` with its token extra. The proxy user `clusternet` needs `create` as well as `get` on `proxies.clusternet.io/sockets/proxy`, because a port forward is a POST. Every operator, and so everyone who knows the login, can reach every online child: keep the list short and the password strong. Set `nodeTerminal.sshPort`, or `NODE_TERMINAL_SSH_PORT` for a local process, when nodes listen on another port.

Unlike the kubectl commands above, the node terminal does use the deployer credential. The dashboard sends three kinds of request with it: a node list, a Pod list and a port forward to the SSH port. The token stays on the server. It is not sent to the browser or written to the dashboard log, and upstream error text that could quote it is not passed on. As with any `kubectl clusternet` call, the parent API server sees it as an impersonation extra, so protect or redact `impersonatedUser.extra` in parent audit records.

### Login, limits and records

Login uses the SSH `password` method or a single hidden keyboard-interactive prompt, and one login submits the password once. Key pairs, one-time codes, agent forwarding and port forwarding are not available in the web terminal. After five rejected passwords from one operator for one node within ten minutes, further attempts by that operator for that node are refused until the window has passed. An operator can hold four sessions at a time and the dashboard 32.

The node’s host key is not compared with a stored value. The connection reaches the node through the parent API, the Hub and the child’s API server, each over its own verified channel, and ends inside the node’s network namespace. The page and the log show the SHA-256 fingerprint of the key the node presented, so a change can be noticed.

The password stays in backend memory for that one handshake. The dashboard does not write it to a file, a cookie, browser storage or a log. The log records the operator, cluster, node, the Pod used for forwarding, the SSH login name, the host key fingerprint, the outcome and the duration of each session. Keystrokes and terminal output pass through unrecorded. Use a bastion where sessions must be recorded.

### Gateway requirements

The page uses one WebSocket per session at `<basePath>/api/remote-diagnostics/ssh`, and reads the node list from `<basePath>/api/remote-diagnostics/nodes`. At the gateway:

- Forward the WebSocket upgrade for this path, and set the same two identity headers on the upgrade request as on the other requests. Without them the backend answers HTTP 401. A dashboard that relies on its own login needs only the upgrade forwarded: the browser sends the session cookie with it.
- Keep the public `Host` header. The backend refuses a request whose `Origin` header is missing or names another host.
- Serve the dashboard over HTTPS, so the browser connects with `wss://` and the password is encrypted on the way to the gateway. Protect the gateway-to-backend hop as described above.
- Let the connection stay open. The backend sends a ping every 20 seconds, which keeps typical idle timeouts from closing it.

The gateway identity is checked when a session starts. A session that is already open continues until it ends or expires. A session opened under the dashboard's own login also closes when that login is signed out or ends.

## kubectl command window on a child

With the command window enabled, **子集群 → kubectl 命令** opens a terminal for the selected child cluster. Type one kubectl command per line. `kubectl` may be left out or written as `kc`. The dashboard runs the real kubectl binary on a pseudo terminal, so `get`, `describe`, `logs -f`, `exec -it <pod> -- sh`, `rollout`, `delete` and the rest behave as in a local terminal, including Ctrl-C. `help` prints a short guide, and `exit` or Ctrl-D ends the session.

```text
kubectl get pods -A
kc -n infra logs -f nginx-controller-abcde --tail=50
kubectl exec -it web-0 -n infra -- sh
kubectl rollout restart ds/nginx-controller -n infra
kubectl edit cm app -n infra
kubectl apply -f -
```

kubectl reaches the child on the same route as the node terminal: through the Hub’s socket proxy with the child’s deployer credential. The kubectl process itself holds no credential. It gets a loopback address with a path that only its session knows, and the dashboard adds the route and the identity there. Each session works in a private temporary directory that is removed when it ends.

### Reading and changing

`ENABLE_CHILD_KUBECTL=true` opens the window read-only. The dashboard then refuses every request that could change the child: all writes, and `exec`, `attach`, port forwards and API proxying into Pods and nodes. The refusal is enforced on the requests, whatever is typed.

`CHILD_KUBECTL_WRITE=true` additionally allows changes, with whatever the deployer credential may do in the child, which is usually everything. In this mode:

- A command that changes the child asks for `y` first and names the cluster. `--dry-run` commands do not ask.
- `kubectl edit` opens the document in an editor on the page instead of a terminal editor. **保存并提交** hands it back to kubectl, which validates and applies it and reopens the editor when the API rejects the change. **取消** changes nothing.
- `kubectl apply -f -` and other commands that read a manifest take it from the terminal: paste the YAML and press Ctrl-D.

### What the window does not do

It is not a shell. A line runs kubectl and nothing else, so pipes, redirects, variables and command substitution are refused. Filter with `-l`, `--field-selector` or `-o jsonpath=...`.

The window reads a line more strictly than kubectl does, so that both always agree on what it means. In front of the subcommand only `-n`, `--namespace`, `--request-timeout` and `-v` are accepted, and the subcommand of `rollout` and `auth` follows them directly. `--` is accepted by `exec`, `run`, `debug` and `create`, and not right after a flag that could take it as its value: write that flag as `--flag=value`.

kubectl cannot use the dashboard host either. Flags that read or write its files are refused (`-f <path or URL>`, `-k`, `--from-file`, `--from-env-file`, `--cert`, `--key`, `--patch-file`, `--custom`, `--kuberc`, `--output-directory` and the output formats that read a template file, `templatefile` among them), as are `cp`, `proxy`, `port-forward`, `plugin`, `config` and `kustomize`. kubectl finds no other program to start. Flags that select another cluster, identity or proxy (`--kubeconfig`, `--server`, `--context`, `--token`, `--as`, `--proxy-url` and similar) are refused: the window always addresses the selected child as its deployer.

### Enable it

The dashboard needs a kubectl binary on its `PATH`, or `KUBECTL_PATH`. Access follows the node terminal: on a local dashboard that listens on a loopback address the browser of the same machine may use it, with a [login](../README.md#login) the account that signed in may, and behind the authenticated gateway only the identities in `CHILD_KUBECTL_OPERATORS` may.

```sh
ENABLE_CHILD_KUBECTL=true CHILD_KUBECTL_WRITE=true KUBE_CONTEXT=<parent context> STATIC_DIR=web/dist go run ./cmd/clusternet-dashboard
```

In a cluster, enable it with the chart. The image carries the kubectl binary, and the chart mounts a scratch directory for the files each window keeps until it closes.

```yaml
auth:
  username: admin
  password: "<at least 8 characters>"
childKubectl:
  enabled: true
  write: false # true also allows changes
```

Behind the authenticated gateway, list the identities under `childKubectl.operators` instead of setting `auth`. The gateway key comes from `nodeTerminal.gatewayKeySecret`, or from the diagnostics Secret when `remoteDiagnostics.enabled=true`. With `rbac.create=true` the chart adds the two permissions of the [node terminal](#enable-it): `get` on Secrets named `child-cluster-deployer` and impersonation of the user `clusternet` with its token.

The image pins one kubectl release. kubectl supports API servers within one minor version of its own. Commands such as `get`, `logs`, `apply` and `edit` also work against older children, but check the commands you rely on.

An operator can open four windows and the dashboard 32. A window closes after 15 minutes without keyboard input and after 8 hours in any case, and whatever still runs in it is stopped. The log records each command that ran with the operator, cluster, exit code and duration. Values that can be secrets are left out of the recorded command: literals, patches, `KEY=value` arguments and everything after `--`. Output is not recorded. The page uses a WebSocket at `<basePath>/api/remote-diagnostics/kubectl` with the gateway requirements of the node terminal.
