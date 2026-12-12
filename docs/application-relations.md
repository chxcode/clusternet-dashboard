# 应用分发排查 / Inspect application distribution

资源状态已同步只说明收到了状态数据。判断应用是否就绪时，请核对各资源的就绪副本数和诊断信息。

以下功能只读取父集群，沿用默认的只读权限。每个视图依据读取时的状态，权限不足、身份冲突和缺报会影响结果。

1. 在 **子集群** 展开集群诊断，打开 **应用**。标签匹配表示该集群符合订阅选择器。实际绑定由调度器决定。筛选「匹配未绑定」「已绑定但标签不匹配」「已绑定未回报」或「发布失败」，点击订阅名查看各资源的回报，点击 Helm 实例查看发布记录。
2. 在 **应用分发** 选择包含 HelmChart 的订阅，打开 **Helm 发布对比**。先选安装命名空间和实例名，再检查哪些目标的声明版本不同、失败或缺少记录。版本来自 `HelmRelease.spec.version`，修订号来自 `status.version`。实际安装的 Chart 版本需另行核实。
3. 打开 **覆盖规则**，选择资源和目标集群。全局覆盖按集群标签筛选，局部覆盖按集群专属命名空间筛选。两阶段分别按优先级从低到高执行，优先级缺失或相同会提示顺序未确定。页面只显示可安全识别的字段前缀，隐藏原始补丁和值。按当前配置匹配的规则可能尚未生效，尤其是 `ApplyLater` 会等待创建对象或相关对象下次更新。[Clusternet 覆盖规则说明](https://clusternet.io/docs/tutorials/multi-cluster-apps/setting-overrides/)
4. 在 **分发资源** 的 Manifest 或 HelmChart 行展开 **引用订阅**，可查看直接引用者和绑定数量。清单核对使用模板内资源的 API 版本、类型、命名空间和名称。若多个 Manifest 指向同一模板，归属待确认。当前列表没有对应项时，仍应单独核实子集群中的运行情况。

## English

These views read parent-cluster data with the default read-only permissions. Incomplete permissions, missing reports and ambiguous identities limit what can be verified.

- Expand a cluster in **子集群**, then select **应用**. Inspect selector matches separately from scheduler bindings. Filter missing bindings or reports and failed releases, then open a linked subscription or release.
- In **应用分发**, select a subscription with a HelmChart and expand **Helm 发布对比**. Compare a specific installation namespace and release name. The requested Chart version comes from `HelmRelease.spec.version`. The controller reports a Helm revision in `status.version`. Verify the installed Chart version separately.
- Expand **覆盖规则** and select the Feed and target. The view checks global selectors and the dedicated namespace of local overrides. It shows only known field prefixes. A configuration match does not confirm application. See [Clusternet override policies](https://clusternet.io/docs/tutorials/multi-cluster-apps/setting-overrides/).
- Under **分发资源**, expand **引用订阅** for a Manifest or HelmChart to review direct subscriptions and their binding counts. The reference check uses the identity of the embedded template. Duplicate templates or absent catalog entries require further investigation.
