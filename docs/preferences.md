# 跨设备偏好同步 / Cross-device preferences

## 使用和可见范围

默认只保存在本机。管理员开启同步后，站点别名、备注、收藏、筛选视图、集群分组和应用覆盖规则可以在不同设备间手动同步。**同一工作区内使用同一个登录账号的人，都能读取和修改该账号的同步内容。** 内置登录只配置一个共用账号。能读取偏好 ConfigMap、备份或浏览器存储的人也可能看到内容，请勿填写凭证或敏感信息。

1. 打开「偏好同步」，选择「预览导入」。核对变更、冲突和跳过项。每项冲突都需选择保留的版本。取消不会上传任何修改。
2. 确认后使用同步副本，原有本机数据保留。在另一台设备使用同一账号预览并确认，即可读取已有配置。
3. 后续修改先保存在浏览器中。再次打开「偏好同步」并重新读取，核对后提交。「已同步」仅说明本机自上次确认后没有改动。遇到版本冲突请重新读取并核对。连接失败后也请先核对服务端是否已收到修改。
4. 同步只更新面板偏好，不修改站点或应用。站点备注依赖 ManagedCluster UID，按 ID 选站点的规则和分组依赖注册 ID。面板按父集群上下文、面板基础路径、存储所在命名空间和名称、登录账号区分数据。修改这些标识可能切换到另一份配置。浏览器同步副本还按 ConfigMap UID 隔离。重建存储后请重新读取并确认。首次启用前请核对原有本机偏好所属的父集群。同一路径与账号的原有本机配置会与首次验证的存储关联。加载面板时若无法核对存储身份，偏好编辑会暂停，待存储恢复后刷新重试。

## 管理员配置

在原有 Helm values 中启用以下选项，保留现有登录设置。示例使用已创建的登录 Secret，其中包含 `username` 和 `password`。如果已配置 `auth.username` 和 `auth.password`，不要再设置 `auth.existingSecret`。

```yaml
auth:
  existingSecret: dashboard-login
preferenceSync:
  enabled: true
  allowedHosts: []  # 通过其他代理访问时填入公开主机名
```

- 按[安装和升级指南](../README.zh-CN.md)升级原 Helm 发布。需要内置登录、单副本和有效的父集群连接。启用 Ingress 后自动包含配置的主机名。其他反向代理应保留公开 Host，请使用 HTTPS。
- Chart 在部署命名空间中创建一个独立的 `<fullname>-preferences` ConfigMap。默认仅授权服务账号对该对象执行 `get` 和 `patch`。若使用 `rbac.create=false`，请自行提供等效权限。每次提交最多 512 KiB，共用 ConfigMap 的数据总量最多 1 MiB。
- 直接运行二进制时先准备专用空 ConfigMap 并配置内置登录。设置 `ENABLE_PREFERENCE_SYNC=true`、`PREFERENCES_NAMESPACE`（默认 `clusternet-system`）、`PREFERENCES_CONFIGMAP`（默认 `clusternet-dashboard-preferences`）以及 `PREFERENCE_SYNC_ALLOWED_HOSTS`（额外主机名，逗号分隔）。未配置内置登录时保留本机模式。
- 停用前先同步需保留的草稿，完成备份。将 `preferenceSync.enabled` 设为 `false` 并升级，重新载入后回到原有本机配置。Chart 标记该 ConfigMap 为保留，停用不会清除已有同步副本或浏览器数据。

## 备份和恢复 / Backup and restore

先核对父集群上下文、命名空间和专用 ConfigMap 名称，分别设置 `PARENT`、`NS`、`STORE`。以下命令需要 `jq`，在受保护的目录中操作。备份包含该 ConfigMap 中**所有账号和工作区**的偏好。

Verify the parent context, namespace and dedicated ConfigMap name before setting `PARENT`, `NS` and `STORE`. Run these commands with `jq` in a protected directory. The backup includes **all accounts and workspaces** in that ConfigMap.

```sh
umask 077
kubectl --context "$PARENT" --namespace "$NS" get configmap "$STORE" -o json \
  | jq -e '{data: (.data // {})}' > preferences-backup.json
```

恢复前暂停同步提交，另存一份当前备份。以下操作覆盖备份中已有的条目，保留备份中没有的条目。目标 ConfigMap 须已创建，身份配置须与备份时一致。遇到冲突请重新核对后再处理。恢复后各设备重新读取，确认差异。

Pause submissions and save a separate current backup before restoring. This patch replaces entries present in the backup and preserves other entries. Provision the destination first and keep the same workspace and login settings. Inspect conflicts before retrying. Re-read the restored data on each device and review the differences.

```sh
kubectl --context "$PARENT" --namespace "$NS" get configmap "$STORE" -o json \
  | jq -e --slurpfile saved preferences-backup.json \
    'select(($saved[0].data | type) == "object") | {metadata: {resourceVersion: .metadata.resourceVersion}, data: $saved[0].data}' \
    > preferences-restore.json &&
kubectl --context "$PARENT" --namespace "$NS" patch configmap "$STORE" \
  --type=merge --patch-file=preferences-restore.json
```

## English

By default, preferences stay in the browser. An administrator can enable manual sync for aliases, notes, favorites, list views, groups and application coverage rules. **Everyone using the same built-in account in a workspace can read and edit its synced preferences.** The built-in login supports one shared account. Those with access to the ConfigMap, backups or browser storage may also read the contents. Keep sensitive data and credentials out of these fields.

- Enable `preferenceSync.enabled` in the existing Helm values and [upgrade the release](../README.md). The YAML above assumes an existing Secret containing `username` and `password`. Keep an existing username/password configuration instead if you already have one. Sync requires the built-in login, one replica and a parent API connection. The configured Ingress hostname is allowed automatically. For other proxies add public hostnames to `preferenceSync.allowedHosts`, preserve the Host header and use HTTPS.
- The Chart provisions `<fullname>-preferences` in the release namespace. Its dedicated Role grants only `get` and `patch` on that ConfigMap. Supply equivalent access if `rbac.create=false`. The request limit is 512 KiB and the ConfigMap data limit is 1 MiB.
- For a standalone binary, configure the login and pre-create a dedicated ConfigMap. Set `ENABLE_PREFERENCE_SYNC=true`, `PREFERENCES_NAMESPACE` (default `clusternet-system`), `PREFERENCES_CONFIGMAP` (default `clusternet-dashboard-preferences`) and `PREFERENCE_SYNC_ALLOWED_HOSTS` (additional hostnames, comma separated). Without a built-in login the binary keeps local mode.
- Open **偏好同步**, preview the import, review changes and resolve conflicts. Cancel to leave both copies unchanged. Confirm to start using a separate synced copy, preserving the original local data. Repeat on another device. Later edits remain drafts until you sync again. **已同步** means this device has no changes since the last confirmation. After a conflict or connection problem, read the server copy again before retrying.
- Sync does not change clusters or applications. Profiles follow ManagedCluster UIDs. Groups and rules that select sites by ID use registration IDs. The parent context, dashboard base path, ConfigMap namespace and name, and login account identify the workspace record. Changing them may select another record. Browser copies also use the ConfigMap UID. Reload and review after recreating the store. Check that the original preferences belong to this parent before importing. The legacy browser slot is associated with the first verified store at that path and account. If the store cannot be identified, preference editing pauses until you refresh with a working store.
- To disable, sync pending drafts and back up the store first. Set `preferenceSync.enabled=false`, upgrade and reload to return to the original browser data. The Chart marks the ConfigMap for retention. Disabling sync leaves stored data in place.
