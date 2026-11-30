# Proposal

## Why

条目收藏的写入路径把「调用方提供了哪些字段」编码进了领域对象（`Subject.tagsSet`），并在一个函数里混合了标签关联、标签统计、收藏字段持久化和派生计数。最近的标签残留修复（#1185）因此需要在一个 300 行的 diff 里同时改动领域对象、repo 和统计逻辑，行为边界（标签替换、清空、shadow ban、计数何时重算）没有单独的规范可依据。

## What Changes

- 引入 `collections.SubjectUpdate` 作为收藏修改的显式命令，字段统一使用 `null.Null[T]`（标签为 `null.Null[[]string]`），从类型上区分「未提供」和「显式设为空值」。
- **BREAKING**（仅内部接口）repo 的 `UpdateSubjectCollection` / `UpdateOrCreateSubjectCollection` 替换为 `LockSubjectCollection`、`SaveSubjectCollection`、`ReplaceSubjectTags`、`RefreshSubjectTags` 和两个计数刷新原语；事务编排移到 ctrl。
- 新增 `SubjectState` 和 `SubjectUpdate.Apply(SubjectState) SubjectState`，用纯值转换完成校验后的字段应用、隐私合并和「想看」评分置 0；不恢复领域实体。
- 把标签持久化拆成两步：`replace` 负责解析/创建标签并替换该用户在该条目上的关联，`refresh` 负责刷新受影响标签的全站计数和条目的 `field_tags` 缓存。
- 派生计数按需重算：仅当收藏类型变化/新建时重算类型分布，仅当评分变化时重算评分分布，仅当标签关联集合变化时刷新标签统计。
- shadow ban 在 ctrl 中根据本次提供的全部内容字段一次性计算，修复「comment 需要审核但 tags 干净时被封禁状态被解除」的问题。
- 按聚合拆分 `internal/collections/infra/mysql_repo.go`，删除 `collection.Subject` 实体（含 `tagsSet` / `TagsSet()`）以及未被使用的 `collections.Update`。
- 不修改数据库结构，不修改公开 HTTP API 的请求/响应格式。

## Capabilities

### New Capabilities

- `subject-collection`: 用户对条目收藏的创建与修改行为，包括部分更新语义、标签、评分、进度、隐私、shadow ban 以及相关派生统计的一致性要求。

### Modified Capabilities

无。

## Impact

- 领域层：`internal/collections/update.go`（新增 `SubjectUpdate` / `SubjectState` / `Apply`）、`internal/collections/domain.go`（Repo 原语接口、删除死代码 `Update`）；删除 `internal/collections/domain/collection/subject.go`。
- 基础设施层：`internal/collections/infra/`（按聚合拆分文件，新增标签持久化单元和计数刷新原语）。
- 调用方：`ctrl/update_subject_collection.go`、`ctrl/update_episode_progress.go`。
- 测试与生成代码：`internal/collections/infra/mysql_repo_test.go`、`internal/mocks/CollectionsRepo.go`（`task mock`）。
- 不变：`chii_subject_interests`、`chii_tag_neue_list`、`chii_tag_neue_index`、`chii_subject_fields` 表结构；HTTP 请求与响应。
