# Design

## Context

- `auth.Repo.GetByToken` 先用 `chii_oauth_access_tokens` 找到 user id 和 scope，再读 `chii_members` 的 `regdate` / `groupid` / `acl`，最后和 `chii_usergroups.perm` 合并成 `auth.Permission`。
- `auth.Service.GetByToken` 把上述结果缓存在 Redis（`auth:token:<token>`，TTL 10 分钟，带 `authCacheVersion`），命中缓存时不再查库；封禁与删除在这里判断（`Permission.BanVisit` / `Permission.Deleted`）。
- `web/handler/common.MiddlewareAccessTokenAuth` 是唯一的认证入口，把 `auth.Auth` 放进 `accessor.Accessor`；`mw.NeedLogin` / `mw.NeedScope` 之后只判断登录状态与 scope。
- 邮箱验证状态在 `chii_memberfields.email_verified`（0 未验证、1 已验证、2/3/4 邮箱变更与注销流程）与 `email_verify_dateline`；`cmd/gen/gorm/main.go` 生成 model 时忽略这两列，因此 Go 侧此前完全看不到它们。
- CDC：`canal` 消费 debezium 输出的 binlog 事件，已经处理 `chii_members`（密码、ACL、用户组变化）与 `chii_oauth_access_tokens`（令牌删除/过期），但没有处理 `chii_memberfields`；debezium 的 `table.exclude.list` 也排除了该表。

## Goals / Non-Goals

**Goals:**

- 未验证邮箱的账号在鉴权层被统一拒绝，不依赖任何路由或 handler 的单独检查。
- 邮箱验证状态随现有令牌缓存加载，不增加逐请求数据库查询。
- 验证状态变化后通过 CDC 立即使缓存失效，不需要等待 10 分钟 TTL。
- 与旧站语义保持一致，历史账号不被误伤。

**Non-Goals:**

- 不修改 `/v0` 的请求/响应结构，不新增错误码字段。
- 不修改登录/令牌签发流程（Go 侧不签发令牌）。
- 不按「只拦截写接口」做局部限制：只读接口同样要求已验证邮箱，与旧站「未验证不允许登录」一致。
- 不增加数据库迁移或新配置项。

## Decisions

### 在令牌解析查询中 left join `chii_memberfields`

`GetByToken` 的 `chii_members` 查询改为 left join `chii_memberfields`，用 `coalesce` 兜底缺失行，随 `UserInfo` 一起返回 `EmailVerified`。缓存未命中时也只多一个 join，不增加往返。

替代方案是新增独立的 `IsEmailVerified(ctx, uid)` 查询：每个请求都要多一次 Redis 读取（或数据库查询），且容易在新增鉴权入口时漏接。

选择 left join + `coalesce` 而不是 inner join：缺少 `chii_memberfields` 行的账号会按「`email_verify_dateline` 为空」处理成已验证，而不是让有效令牌突然变成 401。正常注册流程都会写入该行，这个分支只用于兜底异常数据。

### 在 `auth.Service.GetByToken` 统一拒绝

封禁检查之后增加 `!a.EmailVerified` 判断，返回 `gerr.ErrEmailNotVerified`；`web/handler/common/access_token.go` 把它映射为 403。所有经过令牌认证的请求都走这一条路径，不需要在 `web/routes.go` 上挂额外中间件。

替代方案是按路由加 `mw.NeedEmailVerified`，只挂到 `write:collection` 上。它改动的行为最小，但无法覆盖未来新增的写接口，也让「未验证账号能用只读接口」与 server-private 的行为不一致；server-private 已经在 `userToAuth` 统一拒绝，两侧应当对齐。

### 沿用旧站验证语义

判定为 `email_verified != 0 || email_verify_dateline == 0`。旧站 `FreyaCore::getEmailVerifyState` 把 `email_verified = 0` 且 `email_verify_dateline = 0` 的账号视为已验证，这是邮箱验证上线前的历史数据；不沿用会一次性锁死大量老账号。`email_verified` 为 2/3/4 的邮箱变更/注销流程状态同样按已验证处理，与旧站一致。

### CDC 事件按字段变化失效令牌缓存

`canal.OnMemberFieldChange` 只在 `op = u` 且 `email_verified` 或 `email_verify_dateline` 发生变化时调用 `auth.RevokeUserTokens`，复用 ACL/用户组变化时的失效路径；隐私、签名等无关字段的更新不触发，避免资料编辑造成无谓的缓存重建。

令牌缓存条目里保存了 `EmailVerified`，所以只吊销缓存即可：下一个请求会重新查库并写入新状态。

### 缓存版本升级

`authCacheVersion` 从 1 升到 2。旧版本条目没有 `EmailVerified` 字段，解码后为 `false`，如果不升级版本会在部署后把已验证账号全部判成未验证（直到 TTL 过期）。

## Risks / Trade-offs

- **所有已登录接口对未验证账号返回 403** → 有意收紧，与旧站「未验证无法登录」等价；proposal 中标记为 BREAKING。
- **缓存 TTL 内仍可能存在短暂不一致** → 由 CDC 覆盖：验证/取消验证后 `chii_memberfields` 更新、事件被消费即吊销缓存；CDC 不可用时退化为最多 10 分钟延迟（与封禁状态的处理一致）。
- **放开 `chii_memberfields` 的 binlog 订阅** → 该表包含 `bio`、`privacy`、`blocklist` 等 mediumtext 列，事件体积比其他订阅表大；handler 只读取两个小的整型字段，但 Kafka 流量会增加。已在部署侧确认可以接受。
- **left join 的默认值** → 缺少 `memberfields` 行时按已验证处理，理论上会让异常数据绕过检查；与「按旧站语义兜底」的取舍一致，异常行本身不影响写入逻辑。

## Migration Plan

1. 部署 `deploy` 仓库的 debezium 配置与 Kafka topics，重启 debezium-server（`snapshot.mode: no_data`，只影响后续变更）与 canal 服务。
2. 部署 Go 服务：无数据库迁移，`auth:token:` 旧版本缓存条目在首次请求时按版本号重新加载。
3. 验证：未验证测试账号请求任意已登录 `/v0` 接口应返回 403；在旧站完成验证并等待 CDC 事件后，同一令牌恢复访问。
4. 回滚：回退代码即可；缓存版本号回退后旧条目仍可用，数据库无需处理。

## Open Questions

无。
