# Tasks

## 1. 机械拆分 infra 文件

- [x] 1.1 把 `internal/collections/infra/mysql_repo.go` 按条目收藏、标签、章节收藏、人物收藏拆成 5 个文件，仅移动代码；`go build ./...` 和 `task lint` 通过
- [ ] 1.2 运行 `task test` 与 `task test-db`，确认拆分前后测试结果一致

## 2. 更新命令与纯值转换

- [x] 2.1 新增 `collections.SubjectUpdate`（全部字段使用 `null.Null[T]`，`Tags` 为 `null.Null[[]string]`）、`SubjectState` 和 `SubjectUpdate.Apply(SubjectState)`，删除 `collection.Subject` 实体；单元测试覆盖归一化、想看时评分为 0、未提供 vs 空标签、shadow ban 与隐私合并，`go test ./internal/collections` 通过
- [x] 2.2 删除 `internal/collections/domain.go` 中未被引用的 `collections.Update`；`go build ./...` 通过

## 3. Repo 原语与标签持久化

- [x] 3.1 把 `collections.Repo` 的更新入口拆成 `LockSubjectCollection` / `SaveSubjectCollection` / `ReplaceSubjectTags` / `RefreshSubjectTags` / `RefreshSubjectCollectionCount` / `RefreshSubjectRateCount`；`SaveSubjectCollection` 用 `UpdateSimple` 按列更新，避免清零其他时间列；`go build ./...` 通过
- [x] 3.2 新增 `collectionTags.replace` / `collectionTags.refresh`，把标签解析、关联替换、统计刷新从保存流程中拆出，并注明锁顺序与 `chii_subject_fields` 作为互斥量的原因；`go build ./...` 通过
- [x] 3.3 标签统计改为先锁受影响的 `chii_tag_neue_index` 行、再用当前读统计关联数；MySQL 测试已补充，待 `task test-db` 验证
- [x] 3.4 条件重算移到 ctrl：新建/类型变化重算类型分布，评分变化重算评分分布；MySQL 测试覆盖只改进度不触发类型重算
- [x] 3.5 为 `resolveSubjectTags` 的「少匹配标签」错误补充标签名上下文，不再使用裸 `fmt.Errorf`
- [ ] 3.6 适配并补充 `internal/collections/infra/mysql_repo_test.go`：未提供 tags 保留顺序、`tags: []` 清空关联、标签解析失败整体回滚、返回的收藏状态正确；`task test-db` 通过

## 4. 调用方与生成代码

- [x] 4.1 改造 `ctrl/update_subject_collection.go`：从请求构造 `collections.SubjectUpdate`，一次性计算 shadow ban，用 `ctl.tx.Transaction` 串起 lock → apply → tags → save → refresh，提交后条件重算；`mayCreateTimeline` 使用保存结果
- [x] 4.2 改造 `ctrl/update_episode_progress.go` 使用 `LockSubjectCollection` + `Apply` + `SaveSubjectCollection`；`go build ./...` 通过
- [x] 4.3 运行 `task mock` 重新生成 `internal/mocks/CollectionsRepo.go`，确认没有未提交的生成差异之外的手改
- [ ] 4.4 适配 `web/handler/user` 相关测试并补充 shadow ban 组合场景（脏评论 + 干净标签保持封禁、只改评分不改隐私）；待 `task test` 验证

## 5. 集成验证

- [x] 5.1 `task lint` 通过
- [ ] 5.2 `task test` 通过
- [ ] 5.3 `task test-db` 通过，重点确认 `TestMysqlRepo_ReplaceSubjectCollectionTags` 与新增场景
- [ ] 5.4 对照 `specs/subject-collection/spec.md` 逐条检查实现和测试覆盖，记录未覆盖项
- [x] 5.5 检查最终 diff 无调试代码、无无关格式化、无数据库结构变更

## Workflow follow-up

- 代码评审通过后归档本 change，更新主 specs。
