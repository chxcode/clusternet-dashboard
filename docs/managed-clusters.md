# 编辑父集群中的 ManagedCluster

两个入口默认关闭。启用前请限制访问范围，只有负责集群运维的人员才应获得编辑权限。使用内置登录时，所有登录者共享该面板已启用的能力。使用认证网关时，请保留浏览器的 Host，并限制相应的 API 路径。

| 入口 | Helm values | 单进程环境变量 |
| --- | --- | --- |
| 子集群 → 编辑标签 | `labelEditing.enabled`、`labelEditing.allowedHosts` | `ENABLE_LABEL_EDITING`、`LABEL_EDITING_ALLOWED_HOSTS` |
| 子集群 → 展开集群详情 → 编辑属性 | `clusterPropertyEditing.enabled`、`clusterPropertyEditing.allowedHosts` | `ENABLE_CLUSTER_PROPERTY_EDITING`、`CLUSTER_PROPERTY_EDITING_ALLOWED_HOSTS` |

如需编辑属性，可在现有部署的 values 中加入下列配置，替换示例域名。使用 Chart 管理的 Ingress 时，其主机名自动加入允许列表。环境变量的开关值为 `true`，多个主机名用逗号分隔。

```yaml
clusterPropertyEditing:
  enabled: true
  allowedHosts:
    - dashboard.example.org
```

两个开关相互独立。任一启用后，Chart 复用名为 `*-label-editor` 的 ClusterRole，增加父集群 `clusters.clusternet.io/managedclusters` 的 `patch` 权限。Kubernetes 在资源级授权，服务端负责限定字段并校验请求来源。自管 RBAC 还需保留原有读取权限，包括读取 ManagedCluster 及跨命名空间列出 Subscription。请参阅[权限说明](../SECURITY.md)。

## 标签变更前的订阅预览

更改、添加或移除标签后，面板会对照父端当前标签和你的草稿，列出进入或退出候选范围的订阅和关联资源。点击订阅可另开详情。多个选择器同时命中也只计算一次。预览仅发起读取，只有点击保存才会修改标签。无法确定时会单独提示原因。

预览只考虑标签。资源限制、污点、调度策略以及保存前发生的其他变动都可能影响最终结果。保存后请核对实际绑定和资源回报。

## 编辑属性

打开编辑器时，面板会核对对象 UID 并重新读取父端配置。保存前请核对修改预览。

- **同步模式**决定父端如何参与后续同步，与订阅的复制或分割调度相互独立。Pull 会让父端跳过推送。Push 和 Dual 需要子端上报 AppPusher 已启用，且部署通路可用。未知表示未取得该上报信息。
- **修改父端不会重启或重配子端 agent。** 先核对子端 `--cluster-sync-mode` 和 AppPusher 配置。若 agent 仍以 Dual 且启用 AppPusher 的方式运行，单独把父端改为 Pull 可能导致后续变更无人处理。
- **集群类型**可选择 EdgeCluster 或 StandardCluster，仅调整父端分类。已有空值和其他分类在未编辑时保留。
- **业务污点**按键和作用识别。变更会影响后续调度。系统域名下的键只读，包括初始化和不可调度污点。保存时保留未改条目及原条目的 `timeAdded`。

保存只更新已修改的属性。若对象被同名重建，或所改字段、同一污点的值已发生变化，请重新载入后核对差异。心跳和无关污点的并发变化可在重新读取最新对象后合并。集群 ID、初始化 Base、系统元数据和状态都无法通过该属性接口修改。

保存回执只确认父端写入。下次应用变更后，在订阅的分发详情核对该集群的资源回报。使用 Helm 时也可从保存回执进入相关发布记录。

[上游字段定义](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/apis/clusters/v1beta1/types.go#L191-L230) · [父端与子端部署判定](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/utils/deployer.go#L66-L115) · [控制器维护的污点](https://github.com/clusternet/clusternet/blob/v0.18.1/pkg/known/taints.go)
