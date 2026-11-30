# 网页 SSH 终端本地演示

在子集群列表选择节点，用演示账号登录，再通过网页输入命令。演示进程自带两个模拟节点，使用回环地址提供看台，无需 kubeconfig 或集群资源。

## 运行

从仓库根目录执行以下命令。需要项目使用的 Go 与 Node.js 工具链。

```sh
npm --prefix web ci
npm --prefix web run build
cd hack/ssh-terminal-demo
go run .
```

打开[本地子集群列表](http://127.0.0.1:18102/clusternet/clusters)，在 `terminal-lab` 行点击「主机连接」，选择 `lab-node-a` 的「网页终端（模拟）」。用户名为 `operator`，密码为 `demo-only`。如需更换本机端口，启动时指定 `-port`。

| 操作 | 预期结果 |
| --- | --- |
| 输入错误密码 | 显示登录失败，可重新输入 |
| 登录后执行 `whoami`、`hostname` | 分别返回 `operator`、`lab-node-a` |
| 切换到 `lab-node-b` | A 会话关闭，重新登录后 `hostname` 返回 `lab-node-b` |
| 执行 `help` | 列出可用命令，包括 `pwd` 和 `uptime` |
| 点击「退出登录」或输入 `exit` | 当前会话结束，回到登录表单 |

## 验证范围

演示数据按节点选出唯一就绪的模拟转发 Pod。每个模拟节点有独立的临时 SSH 主机密钥。客户端在私有 Unix 套接字上完成 SSH 握手、主机密钥校验、密码认证及命令请求。支持的命令返回固定的演示数据，闲置五分钟后会话过期。

真实的 Pod 转发、Clusternet 跨集群连接和操作系统 Shell 均在此次模拟范围之外。模拟 HTTP 接口仅在此本地程序中注册，常规 Dashboard 服务和 Helm 安装均无此入口。

正式看台的网页终端经 Clusternet 代理连到子集群节点的 SSH 端口，开启方法见[远程运维说明](../../docs/remote-diagnostics.md#web-terminal-on-child-nodes)。本演示保留用于界面回归。

在此目录运行 `go test -race ./...` 可复查 SSH 握手、节点选择、命令响应、会话归属和失效行为。
