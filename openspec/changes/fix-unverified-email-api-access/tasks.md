# Tasks

## 1. 鉴权结果携带邮箱验证状态

- [x] 1.1 `auth.UserInfo` 增加 `EmailVerified`；`auth.Repo.GetByToken` 改为 left join `chii_memberfields`，按旧站语义计算，缺失行按已验证兜底；`go build ./...` 通过
- [x] 1.2 `auth.Service.GetByToken` 在封禁检查之后拒绝未验证账号，返回 `gerr.ErrEmailNotVerified`；`authCacheVersion` 升到 2；新增 `TestService_GetByTokenEmailNotVerified`，`go test ./internal/auth` 通过
- [x] 1.3 `web/handler/common/access_token.go` 把 `gerr.ErrEmailNotVerified` 映射为 403，文案与 server-private 一致
- [x] 1.4 为 `isEmailVerified` 补充表单测试（已验证、历史账号、等待验证、非 0 状态），`go test ./internal/auth` 通过

## 2. CDC 缓存一致性

- [x] 2.1 `canal/event.go` 注册 `chii_memberfields` 事件，新增 `canal.OnMemberFieldChange`：仅在 `email_verified` / `email_verify_dateline` 变化时调用 `auth.RevokeUserTokens`
- [x] 2.2 新增 `canal/on_member_fields_internal_test.go`，覆盖验证成功、发起验证、无关字段更新、吊销失败；`go test ./canal` 通过
- [x] 2.3 `config.example.toml` 的 `[kafka].topics` 增加 `debezium.bangumi.chii_memberfields`
- [x] 2.4 deploy 仓库（跨仓库）：`infra/docker-compose.yaml` 的 debezium `table.exclude.list` 移除 `memberfields`，`config.toml` 的 topics 增加 `chii_memberfields` 与 `chii_oauth_access_tokens`

## 3. 验证

- [x] 3.1 `go build ./...`、`go vet -tags test ./...`、`golangci-lint run ./internal/auth/... ./web/... ./canal/...` 全部通过
- [x] 3.2 `internal/auth`、`canal`、`web/mw` 单元测试通过
- [ ] 3.3 运行 `task test` 确认 handler 层测试在本机不可用（无 redis）时的替代验证——待 CI 或本地起 redis 后执行
- [ ] 3.4 运行 `task test-db` 验证 `TestMysqlRepo_GetByToken` 在新 join 下的结果，以及 CDC 失效链路
- [ ] 3.5 部署后验证：未验证账号请求 `/v0/me` 返回 403；旧站完成验证并消费 CDC 事件后恢复访问

## Workflow follow-up

- Review 并归档本 change，更新主 specs。
