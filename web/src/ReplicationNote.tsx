import { Copy } from 'lucide-react';

export function ReplicationNote({ preview = false }: { preview?: boolean }) {
  return <aside className="replication-note">
    <Copy size={16} aria-hidden="true" />
    <div>调度方式　<strong>全量复制（Replication）</strong>
      <p>目标范围决定哪些集群参与。每个目标集群独立部署完整应用。例如 Deployment 期望 2 个副本，分发到 3 个集群时每个集群期望 2 个，共 6 个。</p>
      {preview && <p>预览仅显示当前匹配范围。发布后请在分发详情核对实际绑定与就绪副本，缺少回报时状态未知。</p>}
    </div>
  </aside>;
}
