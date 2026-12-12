# 应用分发排查 / Inspect application distribution

资源状态已同步只说明收到了状态数据。判断应用是否就绪时，请核对各资源的就绪副本数和诊断信息。

以下功能只读取父集群，沿用默认的只读权限。每个视图依据读取时的状态，权限不足、身份冲突和缺报会影响结果。

1. 在 **子集群** 展开集群诊断，打开 **应用**。标签匹配表示该集群符合订阅选择器。实际绑定由调度器决定。筛选「匹配未绑定」「已绑定但标签不匹配」「已绑定未回报」或「发布失败」，点击订阅名查看各资源的回报，点击 Helm 实例查看发布记录。
2. 在 **应用分发** 选择包含 HelmChart 的订阅，打开 **Helm 发布对比**。先选安装命名空间和实例名，再检查哪些目标的声明版本不同、失败或缺少记录。版本来自 `HelmRelease.spec.version`，修订号来自 `status.version`。实际安装的 Chart 版本需另行核实。
3. 打开 **覆盖规则**，选择资源和目标集群。全局覆盖按集群标签筛选，局部覆盖按集群专属命名空间筛选。两阶段分别按优先级从低到高执行，优先级缺失或相同会提示顺序未确定。页面只显示可安全识别的字段前缀，隐藏原始补丁和值。按当前配置匹配的规则可能尚未生效，尤其是 `ApplyLater` 会等待创建对象或相关对象下次更新。[Clusternet 覆盖规则说明](https://clusternet.io/docs/tutorials/multi-cluster-apps/setting-overrides/)
4. 在 **应用分发** 展开订阅的 **声明资源**，点击来源名称定位到 HelmChart 或 Manifest。**全局资源引用检查** 可以筛选清单中未找到的资源，以及因权限、标识或模板重复而需要核实的条目。HelmChart 使用完整资源标识，Manifest 使用模板内资源的 API 版本、类型、命名空间和名称。没有命名空间时，只自动识别 Namespace、ClusterRole 等已知的集群级类型，作用范围不明的资源需要另行核实。

## 核对变更可能影响的站点

在 **分发资源** 选择 HelmChart 或 Manifest，筛选「多个订阅共用」「同站点重叠」「未发现引用」或「待核实」。展开 **引用订阅 → 查看站点与配置**。检查使用父端可见的全部订阅和站点，以免查看分组时遗漏其他使用者。

- 两个订阅共用一个 Chart，分别绑定 A、B 和 B、C 时，显示 2 个订阅、3 个站点。B 标记为重叠。共享本身不能说明发生了冲突。
- 选择已确认的站点，查看匹配的全局和局部覆盖规则。对于 HelmChart，可根据站点及订阅身份查看 Helm 发布。归属标识冲突、同一订阅声明多个 Chart 或同一实例有多条记录时，需要另行核对归属。
- 旧绑定只给出集群名时，需能在全部站点中唯一定位。列表不完整、缺少权限或资源标识冲突时，仅统计可确认的站点，保留待核实的原因。没有可见引用也不能直接判定可删除。检查只读取父端记录，不会修改资源或触发发布。

## English

These views read parent-cluster data with the default read-only permissions. Incomplete permissions, missing reports and ambiguous identities limit what can be verified.

- Expand a cluster in **子集群**, then select **应用**. Inspect selector matches separately from scheduler bindings. Filter missing bindings or reports and failed releases, then open a linked subscription or release.
- In **应用分发**, select a subscription with a HelmChart and expand **Helm 发布对比**. Compare a specific installation namespace and release name. The requested Chart version comes from `HelmRelease.spec.version`. The controller reports a Helm revision in `status.version`. Verify the installed Chart version separately.
- Expand **覆盖规则** and select the Feed and target. The view checks global selectors and the dedicated namespace of local overrides. It shows only known field prefixes. A configuration match does not confirm application. See [Clusternet override policies](https://clusternet.io/docs/tutorials/multi-cluster-apps/setting-overrides/).
- In **应用分发**, expand **声明资源** to locate each declared source. **全局资源引用检查** separates missing entries from uncertain matches. A Manifest uses the embedded resource’s API version, kind, namespace and name. A resource with no namespace requires a known cluster-scoped type, such as Namespace or ClusterRole.

### Check the potential impact of a change

Under **分发资源**, select HelmChart or Manifest. Filter the catalog by shared, overlapping, apparently unreferenced or uncertain references. Expand **引用订阅 → 查看站点与配置**. This read-only check uses every visible subscription and site in the parent, independently of the active viewing group.

- Subscriptions bound to A and B, and B and C, respectively, reach three distinct sites. The overlap at B merits a check before editing. Sharing alone does not imply a conflict.
- Select a verified target to inspect matching global and local overrides. For HelmChart, inspect Helm records by subscription and site. Conflicting identities, multiple Charts in one subscription or duplicate instance records leave attribution uncertain.
- Legacy bare names must identify a unique site in the complete inventory. Only confirmed targets count toward the total. Review incomplete inventories, denied requests or conflicting identities separately. Absence of visible references cannot establish that deletion is safe.
