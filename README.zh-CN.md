# Clusternet Dashboard

[English](README.md) · **简体中文**

Clusternet Dashboard 是面向 [Clusternet](https://github.com/clusternet/clusternet) 父集群的轻量运维面板。可以查看集群健康和分发进度，发布 Helm Chart 或原生 YAML，处理失败的发布及注册请求。面板默认只读，各项写操作可独立开启。

通过面板可以排查以下问题：

- **子集群是否就绪？** 查看就绪条件、心跳上报周期、健康探针和最近上报的节点容量。
- **订阅分发到了哪里？** 查看目标集群、分发进度，以及每个目标对各项订阅资源（Feed）的回报。
- **Helm 发布为什么失败或一直等待？** 查看 HelmRelease 的状态，以及所属 Description 记录的阶段和原因。
- **控制面是否正常？** 查看 Clusternet API 资源、控制面 Deployment 的状态条件，以及面板读取各类资源的权限。
- **集群如何注册，哪些配置会下发给它？** 查看注册审批结果、订阅的标签选择器、分发资源和覆盖规则。

子集群列表的「远程运维」一栏提供可选的入口。「kubectl 命令」打开命令窗口，在网页里对子集群执行真实的 kubectl 命令；「主机连接」列出子集群的节点，可经 Clusternet 代理直接在网页终端里用节点账号登录，也可打开节点的 SSH 客户端或堡垒机资产页；经认证网关部署时，「kubectl」可在授权命名空间内查询 Pod、事件和日志。从失败发布也能直接查看关联 Pod 的事件和上一次容器日志。这些入口默认关闭，管理员可分别指定命名空间和节点的访问人员。[配置示例与命令说明](docs/remote-diagnostics.md)

## 工作区操作

- 在标题旁选择「全部集群」或管理命名分组。支持点选站点或输入精确标签，例如 `region=east,env=prod`。保存前可预览成员。总览、子集群、应用分发和 Helm 发布记录沿用同一查看范围。分组不会自动成为发布目标。
- 「运行总览」汇总当前范围内已注册集群最近上报的 CPU 和内存，包括离线站点。每项分别统计上报覆盖数。可分配量是 Pod 可用的上限，不代表当前空闲量。展开「环境分布」可按版本或同步模式筛选集群。
- 使用顶部搜索或 Ctrl / ⌘ + K 查找资源。刷新默认手动，可按需开启定时刷新。页面隐藏或打开对话框时暂停。面板和子集群命令窗口分别显示操作权限。
- 「子集群」可配置显示列、保存筛选、收藏站点并设置别名和备注。展开集群可查看接入检查、关联应用、健康条件及资源详情。[标签预览与可选属性编辑](docs/managed-clusters.md)介绍了如何单独开启父端属性修改。
- 在「应用分发」点击订阅，检查分发进度和各资源回报。查看组内已绑定站点和全局发布进度。使用「分发资源」核对共享资源、重叠站点及关联发布。资源引用分析始终覆盖全局。查看[跨集群 Helm 对比与覆盖规则](docs/application-relations.md)。
- 在「应用覆盖检查」定义独立的目标范围和预期订阅。点击「检查站点」，分别核对标签匹配、调度绑定、资源回报和工作负载就绪状态。可在子集群「接入检查」中为新站点选用相同规则。[覆盖与接入验收](docs/coverage-and-onboarding.md)
- 站点别名、备注、收藏、视图、分组和覆盖规则默认保存在当前浏览器。管理员可选择开启[跨设备偏好同步](docs/preferences.md)。手动预览并确认后，同一工作区的共用账号可见。请勿填写凭证，清理网站数据前请先同步待提交的修改。

## 界面预览

以下截图使用模拟数据。总览中共有 48 个子集群，其中 46 个在线。30 个应用订阅中有一个尚未完成。Helm 的 48 条发布记录中有两条失败。

![运行总览展示子集群健康状况和 Helm 发布状态](docs/screenshots/overview.png)

[分组巡检](docs/screenshots/group-overview.png) · [应用覆盖检查](docs/screenshots/coverage.png) · [夜间模式](docs/screenshots/dark.png) · [手机端总览](docs/screenshots/overview-mobile.png) · [分发资源矩阵](docs/screenshots/report-matrix.png)

分组巡检示例从 48 个站点中选出 24 个华东站点。未分组总览、YAML 编辑与远程终端等示例沿用早期版本截图。

<details>
<summary>查看子集群注册请求</summary>

按申请命名空间或审批结果筛选。已批准的请求受保护，展开详情可查看失败原因和允许的操作。

![注册请求列表中的命名空间筛选、审批结果和行内操作](docs/screenshots/registrations.png)

</details>

<details>
<summary>在 YAML 编辑器中修改 Deployment</summary>

图中的 Deployment 通过订阅持续分发到全部子集群。编辑器支持语法高亮，出现语法错误时可以点击行列号定位。

![夜间模式中的 Deployment 源文件，以及持续分发到全部集群的设置](docs/screenshots/yaml-editor.png)

</details>

<details>
<summary>发布前核对哪些子集群会收到变更</summary>

准备新建 ConfigMap 时，预览列出当前匹配 `rollout=pilot` 的两个集群。以后带有该标签的新集群也会进入分发候选范围。

![确认发布前预览 ConfigMap、订阅和两个匹配的子集群](docs/screenshots/deployment-preview.png)

</details>

<details>
<summary>从子集群列表进入远程运维</summary>

开启远程运维后，子集群列表多出「远程运维」一栏。图中每个子集群都可以打开 kubectl 命令窗口，或进入主机连接查看节点。

![子集群列表，每行的远程运维一栏有 kubectl 命令和主机连接两个入口](docs/screenshots/remote-operations.png)

</details>

<details>
<summary>在网页终端里登录子集群的节点</summary>

「主机连接」列出子集群的节点。网页终端经 Clusternet 代理和节点上的主机网络 Pod 连到节点的 SSH 端口，用节点自己的账号登录。页面上会显示转发连接的 Pod 和节点主机密钥的指纹。

![子集群的节点列表，以及其中一个节点上已登录的网页终端](docs/screenshots/node-terminal.png)

</details>

<details>
<summary>在命令窗口里对子集群执行 kubectl</summary>

命令窗口运行真实的 kubectl。图中的窗口允许修改，修改类命令在执行前要求确认。

![kubectl 命令窗口里的两条查询结果，以及重启 DaemonSet 前的确认提示](docs/screenshots/kubectl-window.png)

</details>

<details>
<summary>用账号登录面板</summary>

配置账号后，打开面板先看到登录页，所有接口和终端只对已登录的浏览器开放。

![面板的登录页](docs/screenshots/login.png)

</details>

## 安全与权限

浏览器向面板后端请求数据。Kubernetes 凭证保存在后端，由后端访问 Kubernetes API。本地开发使用 kubeconfig，部署在集群内时使用 ServiceAccount。

Helm Chart 默认配置只读 RBAC。启用标签编辑会授予 ManagedCluster 的 `patch` 权限。启用发布跟进会授予部署命名空间中一个指定 ConfigMap 的 `get` 和 `patch` 权限。启用版本修改会授予跨命名空间的 HelmChart `patch` 权限。启用失败发布删除会单独授予跨命名空间删除单个 HelmRelease 的 `delete` 权限，不授予 `deletecollection`。部署 Chart 的独立开关会授予 Subscription 的 `create` 权限。原生 YAML 发布和注册请求撤销也有各自的 RBAC 开关。同一部署的所有访问者共用这套 Kubernetes 身份，请通过网关将每项已开启的操作限定给有相应权限的人员。详见[安全政策](SECURITY.md)。

可以开启内置的[登录](#登录)，让所有接口和终端都要先用一个账号登录。未开启时面板自身不做用户认证，请部署在 VPN、私有 Ingress 或具备身份认证的网关后面。通过公网提供访问时，请先配置身份认证。

## 使用 Helm 安装或升级

将 kubeconfig 切换到目标 Clusternet 父集群。OCI Chart 默认使用配套镜像 `docker.io/changxuan/clusternet-dashboard:v0.5.0`。首次安装和升级使用同一条命令，升级时请沿用原有的 release 名称和命名空间。

```bash
helm upgrade --install clusternet-dashboard \
  oci://registry-1.docker.io/changxuan/clusternet-dashboard \
  --version 0.5.0 \
  --namespace clusternet-system --create-namespace
```

**已有自定义配置时**，在升级命令中添加 `--reset-values -f dashboard-values.yaml`，将核对过的配置应用到新版 Chart 的默认值上。可用 `helm get values clusternet-dashboard -n clusternet-system -o yaml` 查看原有覆盖项。移除旧的 `image.tag` 覆盖项可让 Helm 使用与 Chart 配套的镜像。

默认 Service 类型为 ClusterIP。运行端口转发后，即可[打开本地面板](http://localhost:8080/clusternet/)。

```bash
kubectl -n clusternet-system port-forward svc/clusternet-dashboard 8080:80
```

如使用私有 Ingress，将以下设置写入配置文件，用 `-f dashboard-values.yaml` 加载，并将 `nginx` 替换为实际的 IngressClass。

```yaml
ingress:
  enabled: true
  ingressClassName: nginx
  path: /clusternet
```

集群里没有 Ingress 控制器时，可以让 Service 在每个节点上开放一个端口。`service.type: Auto` 在没有 Ingress 通向面板时打开这个 NodePort，也就是 `ingress.enabled` 为 false，或者集群里没有对应的 IngressClass；其余情况保持 ClusterIP。这样同一份配置文件可以用在两类集群上。`Auto` 要求同时开启[登录](#登录)。

```yaml
service:
  type: Auto       # 也可以写 NodePort，不做判断直接开放端口
  nodePort: 30080  # 可选；不写时由 Kubernetes 分配一个空闲端口，之后保持不变
auth:
  username: admin
  password: "<至少 8 个字符>"
```

用 `http://<节点地址>:<端口>/clusternet/` 打开面板。安装结束后 Helm 会打印查询这两个值的命令。

- Helm 只有在真正安装或升级时才能看到集群里的 IngressClass，执行安装的账号需要有列出它们的权限。`helm template`、客户端 dry-run 以及离线渲染 Chart 的工具看不到集群，开启了 Ingress 时会保持 ClusterIP，这类场景请直接写 `NodePort`。设置了 `ingress.ingressClassName` 时，`Auto` 只认这个名字的 IngressClass。
- NodePort 是明文 HTTP。面板密码、会话 Cookie 和在节点终端里输入的内容都不加密，请只在可信的网络里使用。
- 用节点地址访问时，写操作只对已登录的浏览器开放。用指向节点的域名访问时，仍需把域名写进 `allowedHosts`，做法与[经过网关访问](#父集群显示名称与可选操作)相同。

从发布版本的源码安装时，把 OCI 地址替换为 `./charts/clusternet-dashboard`，移除 `--version`。源码 Chart 已固定使用配套的发布镜像。[Chart 默认配置](charts/clusternet-dashboard/values.yaml)

### 登录

配置一个账号后，打开面板先看到登录页，所有接口和终端只对已登录的浏览器开放。

```yaml
auth:
  username: admin
  password: "<至少 8 个字符>"
```

Chart 会把这两个值存进一个 Secret 再交给面板。不想把密码写进 values 文件时，自行创建带 `username` 和 `password` 两个键的 Secret，把名称填到 `auth.existingSecret`；修改这个 Secret 后需要重启 Deployment。本地运行二进制时从环境变量读取账号：

```sh
DASHBOARD_USERNAME=admin DASHBOARD_PASSWORD='<密码>' KUBE_CONTEXT=<父集群 context> STATIC_DIR=web/dist go run ./cmd/clusternet-dashboard
```

- 一次登录有效 12 小时。退出登录、修改密码、重启面板都会让它失效，由它打开的终端也随之关闭。
- 登录状态保存在单个副本的内存里，因此配置了 `auth` 时 Chart 不接受多于一个副本。
- 同一个客户端地址十分钟内登录失败五次后，在这些失败记录过期前不再受理该地址的登录，密码正确也一样。经过 Ingress 或 NodePort 时，所有访问者通常共用一个地址。
- 请通过 HTTPS 提供访问，让密码和会话 Cookie 在传输中加密。
- 这是一个共用账号，日志里所有操作都记在它名下。需要区分操作人时，请在前面放置带身份认证的网关。[登录保护的范围](SECURITY.md#built-in-login)

### 父集群显示名称与可选操作

测试开发版本时，请使用同一源码版本的 Chart 与镜像。

```yaml
env:
  parentClusterName: "Operations hub"
labelEditing:
  enabled: false
releaseOperations:
  triage: false
  chartVersionEditing: false
  deleteFailedRelease: false
  deployCharts: false
  editChartSources: false
  publishNativeWorkloads: false
registrationOperations:
  deleteFailedRequests: false
```

本地运行时，顶栏显示选用的 kubeconfig context。设置 `KUBE_CONTEXT` 可以为当前面板进程指定 context，保留 kubectl 当前使用的 context。部署到集群内时，默认显示「集群内连接」，可通过 `env.parentClusterName` 改成团队熟悉的名称。侧栏显示正在运行的程序版本：发布构建显示镜像的发布标签，源码开发构建显示开发版本标识。

开启编辑后，在「子集群」中选择「编辑标签」即可新增、修改或删除标签。改动标签可能改变与该集群匹配的订阅和覆盖规则。保存时，面板会核对对象 UID 及本次所改标签的原值。如果其他人修改了同一标签，请重新载入，核对后再保存。

按需将上面的开关设为 `true`。本地运行二进制时，对应的环境变量分别为 `ENABLE_LABEL_EDITING`、`ENABLE_RELEASE_TRIAGE`、`ENABLE_CHART_VERSION_EDITING`、`ENABLE_FAILED_RELEASE_DELETION`、`ENABLE_CHART_DEPLOYMENT`、`ENABLE_CHART_SOURCE_EDITING`、`ENABLE_NATIVE_PUBLISHING` 和 `ENABLE_FAILED_REGISTRATION_DELETION`。

- **失败发布跟进**。在「Helm 发布记录」打开失败记录，将本次故障标记为「处理中」「已处理」，或重新打开。团队成员可在失败列表中按跟进状态筛选。状态保存在专用 ConfigMap，Helm 工作负载继续按原配置运行。新上报且可区分的故障从「待跟进」开始。
- **删除失败发布以重新部署**。在「Helm 发布记录」打开失败对象，核对目标集群、命名空间和发布名称后确认。面板对选中的 HelmRelease 提交普通 Kubernetes 删除请求，finalizer 可能卸载目标集群中的工作负载，造成服务中断。提交前，面板会重新检查发布仍为失败状态、控制它的 Description 正常存在且 UID 与所有者引用匹配，并且仍声明该 Chart。
- **查看 HelmChart 影响范围与更改版本**。只读工作区中，打开「分发资源 → HelmChart → 查看影响范围」可查看所有直接引用的订阅、各自已上报的绑定数和去重后的目标标识。启用版本编辑后，「更改 Chart 版本」会展示同一份预览，并支持确认新版本。保存会更新源 HelmChart 的 `spec.version`，健康集群也可能升级。请先确认仓库中存在该精确版本，保存后在发布记录中核对部署结果。调度和覆盖规则仍会影响最终下发范围和配置。

- **从 HelmChart 部署**。在「分发资源 → HelmChart」选择源 Chart，输入订阅名称（最长 52 个字符），选择以下一种目标范围，预览后确认。面板会在源 Chart 所在的命名空间创建一个 Replication 订阅，子集群的安装命名空间取自 Chart 的 `spec.targetNamespace`。
  - **指定集群**保存此次选中的集群 ID。批量选中筛选结果同样会固定这份名单。
  - **按标签持续分发**保存 Kubernetes 标签条件，例如 `env=prod,region in (east,west)`。后续注册或标签变更后符合条件的子集群会进入调度范围。
  - **全部子集群**使用空的 `clusterAffinity: {}`，覆盖当前和未来的子集群。动态规则允许当前匹配数为 0。预览会检查可能争用同一 Helm 发布的订阅，包括未来可能相交的规则。

  预览支持查看和下载即将创建的 Subscription YAML。如果没有可调度的目标，控制器可能报告 FailedScheduling；已安装应用的去留需核对实际绑定与发布记录。打开新建订阅可核对创建结果、实际绑定和各个 Feed 的回报，再到发布记录查看每个目标的 HelmRelease 阶段。同名订阅需要换名。若已有订阅或 HelmRelease 占用同一子集群里的同一 Helm 发布，请核对原发布或调整目标集群。即使源 Chart 位于不同的父集群命名空间，只要 Chart 同名、子集群和安装命名空间相同，两个订阅也可能争用同一个 Helm 发布。上游 v0.14.0 还要求目标集群开启 AppPusher 才能生成 HelmRelease。[v0.14.0 的部署条件](https://github.com/clusternet/clusternet/blob/v0.14.0/pkg/hub/deployer/helm/helm.go#L219-L246) · [v0.18.1 的 Chart 查找与校验](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/controllermanager/deployer/deployer.go#L760-L782)

**新建与编辑部署文件**

本地工作负载草稿、原生发布和 HelmChart 配置编辑器均提供 YAML 语法高亮。点击错误提示中的行列号可跳到出错位置，修正语法后可预览发布范围。超过 256 KiB 的本地草稿仍可点「校验 YAML」手动检查，或点「下载 YAML」保存原文。

启用 `releaseOperations.editChartSources` 后，在 HelmChart 列表点「新建 HelmChart」或某行的「编辑配置」。可从模板开始、导入 YAML，或下载当前编辑内容。支持 HTTP(S)/OCI 仓库、Chart 名称、固定版本、安装命名空间、超时及常用安装选项。预览会列出逐字段差异、直接引用此 Chart 的订阅和已上报绑定数。即使是新建 Chart，也可能满足一个已有订阅的 Feed。确认后写入父集群。已有凭证引用和其他未纳入编辑器的字段会保留。

**原生工作负载发布**。开启 `releaseOperations.publishNativeWorkloads`（二进制为 `ENABLE_NATIVE_PUBLISHING=true`），即可从「新建发布 → 原生 YAML 发布」创建 Deployment、Service、ConfigMap，或从清单及订阅列表打开已有配置。一次发布可包含同一命名空间内的多个 YAML 文档。可以选择全部集群、点选已注册集群的标签，或输入 Kubernetes 标签表达式。预览源文件变更、订阅规则和当前匹配集群后，再确认发布。需要目标命名空间时，请在子集群中事先准备。NodePort、LoadBalancer 类型的 Service 由目标集群分配地址和端口，Headless Service 可以指定 `clusterIP: None`。关闭发布开关时仍可在本地编辑和下载 YAML。

发布通过父集群的 Shadow API 保存模板，再创建或更新 Replication 订阅。修改已被订阅的模板可能马上触发既有分发；跨对象写入可能只完成一部分。遇到部分完成或连接中断，请核对回执和资源列表，再重新预览。成功回执表示父集群已记录配置，后续可在「分发状态」核对绑定和每个 Feed 的回报。[Clusternet Shadow API](https://clusternet.io/docs/user-guide/clusternet-shadow-api/)

**子集群注册**。侧栏「子集群注册」直接打开请求列表。按申请命名空间或审批状态过滤，可对照申请的命名空间、已分配命名空间及当前占用情况。注册请求本身是集群级资源。

开启 `registrationOperations.deleteFailedRequests`（二进制为 `ENABLE_FAILED_REGISTRATION_DELETION=true`）后，可撤销失败、拒绝，以及明确指定命名空间且仍未批准的请求。先核对并修正子端配置或命名空间冲突，再展开该行「详情」并点击「删除请求」，输入请求全名确认。面板重新读取请求身份和分配记录后，仅删除这一条请求。已批准、已关联专属命名空间或 ManagedCluster 的请求会受到保护。

删除后可按 cluster ID 查找新请求。上游 v0.14.0、v0.18.1 的 agent 在等待批准期间会轮询旧请求；若删除后没有新请求，需要由子集群运维让 agent 重新进入注册流程，例如修正配置后重启 agent。同名请求的新 UID 表示新一轮申请，最终以 Approved 及对应 ManagedCluster 为准。[上游注册说明](https://clusternet.io/docs/tutorials/cluster-management/checking-cluster-registration/)

写入接口接受来自回环地址或已配置主机名的同源 JSON 请求。已通过内置登录页登录的浏览器，也可以直接用 IP 地址访问这些接口，例如经由 NodePort。Chart 会将所配置的 Ingress 主机名加入已启用功能的允许列表。如果通过其他网关访问，请用 `labelEditing.allowedHosts` 配置标签编辑的主机名，用 `releaseOperations.allowedHosts` 配置发布操作、原生 YAML 发布和注册请求撤销的主机名。本地运行二进制时，对应环境变量分别为 `LABEL_EDITING_ALLOWED_HOSTS` 和 `WORKSPACE_WRITE_ALLOWED_HOSTS`。网关需保留请求的 `Host` 头。

## 如何贡献

[报告问题](https://github.com/chxcode/clusternet-dashboard/issues)时，请注明面板版本、复现步骤、预期结果和实际结果。提交代码或文档改动前，请先阅读[贡献指南（英文）](CONTRIBUTING.md)。

- [在本地运行面板](CONTRIBUTING.md#run-the-dashboard-locally)。有 Clusternet 集群时可以查看真实数据，没有集群时也能启动面板。
- [验证改动](CONTRIBUTING.md#verify-your-change)，然后向 `main` 分支[提交 Pull Request](CONTRIBUTING.md#open-a-pull-request)。
- 维护者可按[发布指南（英文）](docs/releasing.md)发布并验证版本。推送版本标签会触发工作流，向 Docker Hub 发布多架构镜像和 OCI Helm Chart。

如发现疑似安全漏洞，请按照[安全政策（英文）](SECURITY.md)私下报告。

## API 接口

以下路径相对于 `BASE_PATH`，默认前缀为 `/clusternet`。只读权限即可查看 HelmChart 影响预览。各项写操作和源文件读取分别由对应功能开关控制。

```text
GET /api/health
POST /api/login
POST /api/logout
GET /api/context
GET /api/namespaces
GET /api/events
GET /api/clusternet/resources
GET /api/clusters
GET /api/registrations
DELETE /api/registrations/{name}
POST /api/native-sources/{namespace}/{name}/{kind}
POST /api/native-workloads/{namespace}/{name}/source
POST /api/native-workloads/{namespace}/{name}/preview
POST /api/native-workloads/{namespace}/{name}/apply
PATCH /api/clusters/{namespace}/{name}/labels
POST /api/clusters/{namespace}/{name}/label-impact
POST /api/clusters/{namespace}/{name}/property-snapshot
PATCH /api/clusters/{namespace}/{name}/properties
GET /api/clusters/{namespace}/{name}/applications?uid={uid}
GET /api/clusters/{namespace}/{name}/globalizations
GET /api/subscriptions
GET /api/subscriptions/{namespace}/{name}
GET /api/manifests
GET /api/globalizations
GET /api/localizations
GET /api/feedinventories
GET /api/helmcharts
GET /api/helmcharts/{namespace}/{name}/version-impact
POST /api/helmcharts/{namespace}/{name}/version
POST /api/helmcharts/{namespace}/{name}/deployment-preview
POST /api/helmcharts/{namespace}/{name}/deployments
POST /api/helmcharts/{namespace}/{name}/source
POST /api/helmcharts/{namespace}/{name}/source-preview
POST /api/helmcharts/{namespace}/{name}/source-save
GET /api/bases
GET /api/helmreleases
DELETE /api/helmreleases/{namespace}/{name}
GET /api/release-triage
POST /api/helmreleases/{namespace}/{name}/triage
GET /api/helmrelease-events?namespace={namespace}&uid={uid}
GET /api/description-status?namespace={namespace}&name={name}&uid={uid}
GET /api/diagnostics
```

配置了[登录](#登录)后，除前三个接口外，其余接口在浏览器登录前一律返回 HTTP 401，并带响应头 `X-Dashboard-Login: required`。从面板自身的页面向 `login` 提交 JSON 格式的 `username` 和 `password`，即可取得会话 Cookie。

提交跟进状态时传入 `uid`、`incident`、`before` 和 `state`。其中 `incident` 取失败 HelmRelease 返回的 `triageIncident`，状态可选 `open`、`investigating`、`resolved`。更改版本时，先从影响预览读取 `uid`、`currentVersion` 和 `fingerprint`，再附上 `newVersion` 提交。遇到 HTTP 409 时，请重新读取并确认。

向 `deployment-preview` 提交 `name` 和 `targetMode`。固定模式 `fixed` 传 `targets`（各含 namespace、name、uid），标签模式 `selector` 传 `selector` 字符串，全部模式 `all` 只传模式和名称。预览返回当前匹配、规则和冲突。确认时将预览指纹加入原请求体并提交到 `deployments`。HTTP 201 表示父集群已记录部署意图。

源配置接口仅在开启编辑时可用。向 `source` 提交 `{}` 读取可编辑的 YAML、UID 和资源版本。向 `source-preview` 提交 `mode`（`create` 或 `edit`）及 `yaml`，编辑时附上刚读取的 `uid` 和 `resourceVersion`。核对字段差异与引用后，将原请求和 `fingerprint` 提交至 `source-save`。发生冲突时重新核对源版本。

删除请求的 JSON 需包含选中 HelmRelease 的 `uid` 和 `resourceVersion`，两者均为字符串，并作为 Kubernetes 删除的前置条件。收到 HTTP 202 表示删除已受理。请刷新发布记录，按相同命名空间和名称查找新 UID 的对象，跟踪其阶段是否变为 `deployed`，并核对目标集群中的工作负载。

## 运维排查

- 在「运行总览」查看集群与发布数量。点击「Helm 失败发布」可打开已筛选的列表，再选择一条发布记录查看控制器回报和关联资源。「刷新」会重新加载当前视图。
- 在「应用分发」查看每个订阅的分发方式。`Replication` 给每个选中的目标分发完整应用，`Dividing` 按静态权重或动态调度策略在目标间分摊工作负载副本。打开订阅的分发详情可对照已注册数、标签匹配数和调度器回报的绑定数，并展开匹配标签但未列入绑定的集群名单。「运行总览」展示跨订阅去重后的已绑定集群数。[Clusternet 多集群调度策略](https://clusternet.io/docs/tutorials/multi-cluster-apps/)
- 在「子集群」筛选「状态未知」，展开「查看诊断」可看到控制器给出的原因、最近状态观测时间及资源快照。总容量和可分配量来自最近一次上报；实时利用率需要单独的指标数据源。
- 发布筛选条件与当前选择的订阅会保存在页面 URL 中，便于分享排查位置。打开发布详情时，面板通过命名空间、名称和 UID 读取所属 Description 的状态，分别展示 HelmRelease 和 Description 的回报。父集群事件可能已过保留期。
- **失败发布如何恢复？** 上游 Clusternet v0.14.0 至 v0.18.1 会跳过仅更新普通注解的 HelmRelease。正常删除时，无论是否启用 `atomic`，部署器都会先调用 Helm 卸载，再移除 finalizer。对象实际删除后，所属 Description 会收到事件。如果它仍声明该 Chart 且控制器可用，便可重建发布。v0.14.0 在这条创建路径上还要求目标集群启用 AppPusher。如果控制器已判定集群失联，可能直接移除 finalizer，在子集群留下工作负载。[v0.14.0 的创建条件](https://github.com/clusternet/clusternet/blob/v0.14.0/pkg/hub/deployer/helm/helm.go#L219-L245) · [v0.18.1 的更新过滤器](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/controllers/apps/helmrelease/helmrelease.go#L75-L94) · [卸载流程](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/utils/deployer.go#L145-L159) · [所有者收到删除事件](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/controllers/apps/description/description.go#L106-L133) · [失联集群的处理](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/controllermanager/deployer/helm/helm.go#L403-L410)
- 较早版本的 Clusternet 可能不提供 `status.completedReleases`。此时页面展示已观测到的回报，完成数显示为未知。
- 面板是可选组件，可独立于 Clusternet 核心组件升级。

## 致谢

感谢每一位为面板提出建议、测试功能、完善文档或贡献代码的人。我们在项目最初的设计与实现中使用了 [Hermes Agent](https://github.com/NousResearch/hermes-agent)，后续开发也得到了 Codex 的协助。欢迎贡献者选择适合自己的工具和模型参与项目。

## 许可证

本项目采用 Apache License 2.0，详见 [LICENSE](LICENSE)。
