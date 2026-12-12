# 应用覆盖与新站点接入验收

## 检查漏发或未就绪的站点

假设共有 48 个站点需要安装同一个应用，订阅选择器只选中了 47 个。订阅可以显示 47/47 完成。要找出漏掉的第 48 个站点，请在「应用管理 → 应用覆盖检查」中新增规则。

1. 选择全部站点、指定注册 ID 或一组独立的标签条件。逗号分隔的条件需要同时满足。若希望发现缺失的标签，请避免使用同一个标签来定义预期范围。
2. 选择一个或多个应当绑定的订阅，保存规则。页面先显示各订阅的已绑定、未绑定和未知数量。切换站点分组会改变当前明细范围，规则的预期站点和全量统计保持不变。
3. 点击「检查站点」按订阅读取详情。按异常类型筛选，点击站点、订阅或「资源回报」核对原始依据。同一站点出现多个异常时，异常站点只计一次。有部分证据不完整时，该站点也可能出现在「待核实」中。

| 检查 | 判断依据 |
| --- | --- |
| 标签 | 父端按当前订阅选择器匹配站点。修改标签后可能暂时出现已绑定但不匹配的状态。 |
| 绑定 | 调度器上报的实际绑定。旧格式只带名称时需要在整个工作区唯一。 |
| 回报 | 只核对当前资源清单。未回报、部分缺报、未同步、归属冲突分别显示。注册 ID 重复时，即使站点绑定可辨认，也不能确认回报归属。 |
| 就绪 | 对照已上报副本数与就绪数，并核对不可用副本数。上报数为零、就绪数缺失或大于上报数时，单凭这组计数无法判断就绪。配置类资源单独核对同步状态。 |

`replicas` 统计现有的非终止 Pod。即便现有的 1 个 Pod 已就绪，只要 `unavailableReplicas` 仍为 2，应用就还有 2 个不可用副本，面板会提示未就绪。未创建的 Pod 也可能计入不可用副本。

权限不足、记录冲突或名册与详情读取期间绑定发生变化时，先刷新再核对。检查只读，不会补标签、改订阅或发布。规则默认保存在本机，可选用[偏好同步](preferences.md)。

## 验收新站点

1. 在「子集群注册」展开请求详情，查看审批结果和接入进度。尚无审批结果且未分配资源、没有冲突证据时，会提示「等待审批 · 结果未上报」。获批后可能仍在等待创建 ManagedCluster。注册 ID、专属命名空间和已分配集群名称能够相互核实时，可点击站点进入诊断。
2. 在「子集群」展开诊断和「接入检查」，查看申请记录、Agent 版本、连接、心跳、CPU 与内存。面板用浏览器时间与最后上报时间比较，超过 3 个已上报的心跳周期时提示过期。这个提示供巡检使用，不会修改连接状态。历史申请记录缺失时仍能检查当前上报。
3. 在「验收规则」中选择已保存的应用覆盖规则。即使该站点不在规则的常规范围内，也会核对它是否满足所选规则的标签要求和必需应用。选择只用于本次查看。未选择时显示「未配置」。
4. 点击「重新检查」核对最新结果。必需应用需要有可核实的就绪依据。离线、心跳过期或无法确认上报时效时，历史回报仍可查看，业务验收显示「待核实」。仅有绑定、同步或缺少就绪指标时，面板不会宣称业务验收通过。此处未探测业务端口、视频流或实际服务质量。

## English

Under **应用覆盖检查**, define an independent set of expected sites using all registered clusters, registration IDs or exact label pairs. Select required subscriptions and save. To catch a missing label, avoid making it a prerequisite for entering the expected set. The active group narrows the displayed rows while keeping totals for the original scope. Select **检查站点** to load subscription details on demand. The four checks cover selector matches, scheduler bindings, current resource reports and workload readiness. A site counts once per summary and may have both confirmed problems and unknown evidence. The checks do not change workloads or scheduling. Rules stay in the browser by default and support [optional preference sync](preferences.md).

A positive `unavailableReplicas` count blocks readiness even if every existing pod is ready. The reported `replicas` count covers existing non-terminated pods. A missing readiness metric, a reported count of zero or inconsistent replica counters cannot establish readiness. Duplicate registration IDs prevent attribution of reports even when qualified binding names are available.

Open a registration request under **子集群注册** to verify approval and the assigned ManagedCluster. Under **子集群**, expand the site's **接入检查**. The dashboard flags reports older than three reported heartbeat intervals using the browser clock. This advisory leaves the connection state unchanged. Offline sites and stale or unverifiable heartbeats keep their historical reports visible but require verification before acceptance. Choose a saved rule under **验收规则** to check this specific site even if its labels would normally exclude it. This selection applies to the current inspection. Select **重新检查** after changes. Application acceptance requires workload readiness evidence from the parent. The dashboard does not probe business endpoints or video streams.
