# Proposal

## Why

Go 服务端（`bangumi/server`）的鉴权链路从未读取 `chii_memberfields.email_verified`：`cmd/gen/gorm/main.go` 在生成 model 时直接忽略该列，`auth.Service` 返回的 `Auth` 没有验证状态，`mw.NeedLogin` / `mw.NeedScope` 只判断登录与 scope。结果是不论 `chii_members` 里的账号处于什么验证状态，只要持有有效的访问令牌，就可以调用全部 `/v0` 已登录接口，包括条目、章节、角色、人物和目录的收藏写入。

旧 PHP 站是在登录环节拦截的（`logging.php` 调 `FreyaCore::isEmailVerified`，未验证账号报 `login_activation_required`），也就是说旧站从来没有在具体动作上单独判断过。新 API 没有移植这个检查，所以未验证账号能直接写入数据。

## What Changes

- 解析访问令牌时通过 `chii_members` left join `chii_memberfields` 一并加载 `email_verified` 与 `email_verify_dateline`，`auth.UserInfo` 增加 `EmailVerified`。
- `auth.Service.GetByToken` 在封禁检查之后统一拒绝未验证账号，返回 `gerr.ErrEmailNotVerified`；访问令牌中间件把它映射成 403。所有 `/v0` 已登录请求（包括只读接口）都受影响，不再按路由或 handler 逐个判断。
- 沿用旧站 `FreyaCore::isEmailVerified` 语义：`email_verified != 0` 或 `email_verify_dateline == 0` 视为已验证；仅当 `email_verified == 0` 且 `email_verify_dateline != 0` 时视为未验证。
- 鉴权缓存的版本号从 1 升到 2，避免读到不带 `EmailVerified` 的旧缓存条目。
- `chii_memberfields` 的 CDC binlog 事件在 `email_verified` / `email_verify_dateline` 变化时吊销该用户的令牌缓存，使验证状态在下一个请求生效，而不是等缓存 TTL。
- **BREAKING**：未验证邮箱的账号将无法再通过 `/v0` 调用任何需要登录的接口。

## Capabilities

### New Capabilities

- `account-email-verification`: 邮箱验证状态如何从数据库进入 Go 服务端的鉴权结果，未验证账号访问 `/v0` 的权限边界，以及验证状态变更后的缓存一致性要求。

### Modified Capabilities

无。

## Impact

- 代码：`internal/auth/domain.go`（`UserInfo` / `Auth`）、`internal/auth/mysql_repository.go`（token 查询）、`internal/auth/service.go`（拒绝逻辑、缓存版本）、`domain/gerr/error.go`（新错误）、`web/handler/common/access_token.go`（错误映射）、`canal/event.go` + `canal/on_member_fields.go`（CDC 失效）。
- 部署配置（跨仓库）：`deploy/infra/docker-compose.yaml` 的 debezium `table.exclude.list` 去掉 `memberfields`，`deploy/config.toml` 的 Kafka topics 增加 `chii_memberfields` 与 `chii_oauth_access_tokens`；`config.example.toml` 同步。
- 行为：未验证账号的所有已登录 `/v0` 请求返回 403；在旧站完成验证并处理后 CDC 事件后立即恢复访问。
- 兼容性：`email_verify_dateline` 为空的历史账号按已验证处理，避免误伤；封禁/删除账号仍然返回原有的封禁错误（优先级高于邮箱验证）。
- 数据库：无迁移，只读取现有列。
- 其他服务：server-private 侧的同名 change 已按相同语义实现，两侧行为一致。
