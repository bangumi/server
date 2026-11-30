# account-email-verification Specification

## Purpose

定义邮箱验证状态如何进入 Go 服务端（`bangumi/server`）的鉴权结果，未验证账号访问 `/v0` 的权限边界，以及验证状态变更后的缓存一致性要求。

## Requirements

### Requirement: 未验证邮箱的账号禁止访问已登录 API

当账号的邮箱验证状态为未验证时，任何携带该账号访问令牌的 `/v0` 请求 SHALL 返回 403，与具体路由和 handler 无关。

#### Scenario: 未验证账号写入收藏

- **WHEN** 未验证邮箱的账号携带访问令牌调用 `POST /v0/users/-/collections/:subject_id`
- **THEN** 返回 403，且不写入收藏、不产生时间线

#### Scenario: 未验证账号访问只读接口

- **WHEN** 未验证邮箱的账号携带访问令牌调用任意需要登录的只读接口，例如 `GET /v0/me`
- **THEN** 同样返回 403

#### Scenario: 匿名请求

- **WHEN** 请求不带 `Authorization` 头
- **THEN** 不受邮箱验证检查影响，按接口原有匿名权限处理

#### Scenario: 已验证账号

- **WHEN** 已验证邮箱的账号调用需要登录的接口
- **THEN** 正常通过鉴权，行为与改动前一致

#### Scenario: 封禁账号

- **WHEN** 未验证邮箱的账号同时处于封禁或删除状态
- **THEN** 返回封禁错误（`account is banned`），封禁判断优先于邮箱验证

### Requirement: 邮箱验证状态与旧站语义一致

鉴权 SHALL 使用旧站 `FreyaCore::isEmailVerified` 的判定：`email_verified` 非 0，或 `email_verify_dateline` 为 0 时视为已验证；仅当 `email_verified` 为 0 且 `email_verify_dateline` 非 0 时视为未验证。

#### Scenario: 历史账号

- **WHEN** 账号的 `email_verified = 0` 且 `email_verify_dateline = 0`
- **THEN** 视为已验证，不被新检查拦截

#### Scenario: 等待验证的新账号

- **WHEN** 账号的 `email_verified = 0` 且 `email_verify_dateline` 非 0
- **THEN** 视为未验证，请求返回 403

#### Scenario: 非 0 验证状态

- **WHEN** 账号的 `email_verified` 为 1、2、3 或 4
- **THEN** 视为已验证，与旧站一致

#### Scenario: 缺少 memberfields 行

- **WHEN** 账号在 `chii_memberfields` 中没有对应行
- **THEN** 按已验证处理，访问令牌仍然有效

### Requirement: 验证状态变更后权限及时生效

`chii_memberfields` 的邮箱验证字段发生变化时，系统 SHALL 使该用户的令牌缓存失效，使新的验证状态在下一次请求生效，不需要等待缓存 TTL。

#### Scenario: 旧站完成邮箱验证

- **WHEN** 用户在旧站完成邮箱验证，`chii_memberfields` 更新并产生 CDC 事件
- **THEN** 事件处理完成后，该账号的已登录请求不再返回 403

#### Scenario: 验证状态被撤销

- **WHEN** `chii_memberfields` 的 `email_verified` 变为 0 且 `email_verify_dateline` 非 0
- **THEN** 事件处理完成后，该账号的已登录请求开始返回 403

#### Scenario: 无关的 memberfields 更新

- **WHEN** `chii_memberfields` 更新但 `email_verified` 与 `email_verify_dateline` 均未变化
- **THEN** 不吊销令牌缓存

#### Scenario: CDC 不可用

- **WHEN** CDC 事件未能送达
- **THEN** 鉴权结果退化为在令牌缓存 TTL（10 分钟）后生效
