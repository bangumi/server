# Design

## Context

现状见 `proposal.md`。影响实现选择的约束：

- 数据表由旧站共享，不能改结构；`chii_subject_interests` 以 `interest_id` 为主键，`chii_tag_neue_list` 没有主键列，`chii_subject_fields.field_tags` 是派生缓存。
- 数据访问使用 GORM Gen（`dal/query`、`dal/dao`），生成代码不可手改。
- 仓库已有 `internal/pkg/null.Null[T]`，收藏相关请求结构（`web/req`、`ctrl`）已经在使用 `null.String` / `null.Uint8` 等别名。
- `Repo` 接口由 mockery 生成 mock，修改接口后需要 `task mock`。
- 写路径可能被外层事务包裹（`ctrl/update_episode_progress.go` 使用 `WithQuery(tx)`），因此 repo 内部不能再假设自己是事务的起点；GORM 的嵌套 `Transaction` 会退化为 savepoint。

## Goals / Non-Goals

**Goals:**

- 用类型表达「字段是否被提供」，移除领域对象上的持久化状态。
- 让一次收藏写入的步骤线性、可读、可分别测试：加载 → 应用更新 → 写收藏 → 写标签关联 → 刷新统计。
- 只在数据确实变化时执行派生统计重算。
- 定义并固定标签、shadow ban、时间戳、计数的行为边界（见 `specs/subject-collection/spec.md`）。

**Non-Goals:**

- 不改数据库结构，不改 HTTP 请求/响应格式。
- 不把收藏计数改成增量维护（delta）；本次仍使用重算，保证能自愈历史漂移。
- 不改章节收藏和人物收藏的业务语义；只做文件拆分。
- 不引入新的缓存或消息队列。

## Decisions

### 1. 用 `collections.SubjectUpdate` 表达修改命令

```go
type SubjectUpdate struct {
    Comment   null.Null[string]
    Tags      null.Null[[]string]
    Type      null.Null[collection.SubjectCollection]
    Rate      null.Null[uint8]
    Vols      null.Null[uint32]
    Eps       null.Null[uint32]
    Private   null.Null[bool]
    ShadowBan null.Null[bool]
}
```

放在 `internal/collections/update.go`，和 `Repo` 接口同包。`internal/collections/domain/collection` 只保留值类型（`UserSubjectCollection`、`SubjectCollection` 等），不再承载实体或更新方法；ctrl 和 repo 共享同一个命令类型，也不会形成循环依赖。

选择 `null.Null[T]` 而不是指针：

- 仓库已有该泛型工具，`Collections.Update`（死代码，本次删除）和 `web/req` 都用它表达可选字段。
- `Tags` 用 `null.Null[[]string]`：`Set=false` 表示未提供，`Set=true, Value=[]` 表示清空，避免再引入 `tagsSet` 之类的实体状态。
- 指针版本需要到处判空，且 `*[]string` 与 `[]string` 混用容易产生新的 nil 语义。

备选方案是「对比修改前后的实体，差异即修改」。否决原因：无法区分「未提供 tags」和「提供了与当前相同的 tags」。后者需要仍然执行关联替换以自愈历史脏数据（#1185 的存量数据），差异法会丢掉这个信号。

### 2. 用纯值转换应用更新

```go
type SubjectState struct {
    ID          uint64
    SubjectID   model.SubjectID
    SubjectType uint8
    Type        collection.SubjectCollection
    Rate        uint8
    Privacy     collection.CollectPrivacy
    Comment     string
    HasComment  bool
    Tags        []string
    VolStatus   uint32
    EpStatus    uint32
}

func (u SubjectUpdate) Apply(cur SubjectState) SubjectState
```

`SubjectState` 只是收藏行可变字段的快照，不带持久化状态：没有 `tagsSet`、没有 getter/setter，也不需要隐式构造函数。`Apply` 按固定顺序执行：评论 → 标签 → 卷进度 → 章节进度 → 类型 → 评分 → shadow ban → 隐私；评分放在类型之后，保证「想看」把评分置 0。

`ShadowBan` 由 ctrl 计算成一个值：本次提供了评论或标签时，对全部提供的内容字段求「是否需要审核」；任一需要则 `ShadowBan=true`，否则 `ShadowBan=false`。拥有 `BanSubjectInterest` 权限时直接为 `true`。这替代了现在按字段分别调用 `ShadowBan` 的写法，修复后一次调用覆盖前一次的问题。

### 3. Repo 只提供原语，事务在 ctrl

```go
LockSubjectCollection(ctx, userID, subject, allowCreate) (SubjectState, bool, error)
SaveSubjectCollection(ctx, before, after SubjectState, at, ip, created) (collection.UserSubjectCollection, error)
ReplaceSubjectTags(ctx, userID, subject, at, tags) ([]string, []uint32, error)
RefreshSubjectTags(ctx, subjectID, affected) error
RefreshSubjectCollectionCount(ctx, subjectID) error
RefreshSubjectRateCount(ctx, subjectID, before, after) error
```

`ctrl.UpdateSubjectCollection` 用 `ctl.tx.Transaction` 和 `ctl.collection.WithQuery(tx)` 串起这些原语；repo 不再拥有「一次收藏更新」的完整流程，只负责锁、SQL、标签 ID 解析和计数聚合。这样业务规则集中在 ctrl（提交后重算条件、shadow ban、timeline）和 `internal/collections`（`Apply`），repo 实现可以只通过 SQL 测试。

### 4. 保存流程

```text
ctrl.UpdateSubjectCollection
  buildSubjectUpdate            校验、归一化、一次性决定 shadow ban
  ctl.tx.Transaction
    repo.LockSubjectCollection  插入（允许创建时）或 SELECT ... FOR UPDATE
    update.Apply(state)         纯值转换
    repo.ReplaceSubjectTags     仅当 update.Tags.Set：解析标签 + 替换关联
    repo.RefreshSubjectTags     仅当关联集合变化：刷新标签统计 + 条目缓存标签
    repo.SaveSubjectCollection  唯一的收藏行写入
  commit
  refreshSubjectCounts          新建/类型变化重算类型分布；评分变化重算评分分布
  mayCreateTimeline             使用保存结果，不再二次读取
```

`SaveSubjectCollection` 用 `UpdateSimple` 按列更新，只写本次涉及的列；时间列按 `created` 或类型变化选择，不会把其他时间列清零。派生计数在提交后执行，失败只记录日志（与现状一致），不改变已提交的收藏。

### 5. 标签持久化拆成两个职责

- `collectionTags.replace(ctx, tx, userID, subject, at, names)`：锁定条目的 `chii_subject_fields` 行（它是 `field_tags` 缓存的互斥量）、解析或创建标签索引、对比并替换该用户的标签关联。返回规范化标签名和受影响的标签 ID。
- `collectionTags.refresh(ctx, tx, subjectID, affected)`：刷新受影响标签的全站计数，再用该条目的全部关联重建 `field_tags` 缓存。

锁顺序固定为 `chii_subject_interests` → `chii_subject_fields` → `chii_tag_neue_index` / `chii_tag_neue_list`，并在代码注释中说明。

计数一致性：现有 SQL 在 REPEATABLE READ 下用 `count(1)` 子查询重算，读视图可能早于其他事务的提交。实现时先对受影响的 `chii_tag_neue_index` 行加 `FOR UPDATE`，再用当前读（`SELECT ... FOR UPDATE`）统计每个标签的关联数，使同一标签的并发写入串行化；如果锁范围在压测中不可接受，退回 delta 增减方案。两种方案都必须在同一个事务内完成，保证标签关联和计数一起提交。

`resolveSubjectTags` 的两趟查询（查 → 建 → 再查）保留，用于拿到自增 ID；「少匹配一个标签」改为带标签名上下文的错误，不再使用裸 `fmt.Errorf`。

### 6. 文件拆分

`internal/collections/infra/mysql_repo.go` 按聚合拆分：

- `mysql_repo.go`：`mysqlRepo`、构造函数、`WithQuery`。
- `mysql_repo_subject.go`：条目收藏的读写与保存流程。
- `mysql_subject_tags.go`：`collectionTags` 的解析、替换、统计刷新。
- `mysql_repo_episode.go`：章节收藏。
- `mysql_repo_person.go`：人物收藏。

拆分只移动代码，行为不变，单独成一个提交，便于 review。

### 7. 删除死代码

`internal/collections/domain.go` 中的 `collections.Update` 没有任何引用，且 `Tags` 仍是裸 `[]string`；本次用 `collections.SubjectUpdate` 取代其角色，直接删除。`collection.Subject` 实体（含 `tagsSet` / `TagsSet()`）整体删除，不再保留。

## Risks / Trade-offs

- **依赖 `(interest_uid, interest_subject_id)` 唯一索引**：`lockSubjectCollection` 的 upsert 判定依赖它；缺失时会插入重复行。→ 在函数注释中写明，并在部署前确认生产库索引与测试库一致。
- **标签计数的并发覆盖**：见决策 5。→ 当前读 + 行锁；仍不可行时改 delta，并把两种方案的取舍记录在代码注释。
- **提交后重算失败导致统计暂时漂移**：现状即如此，下一次相关写入会自愈。→ 保持失败只记日志，不把用户写入回滚。
- **只改评论/进度不再触发类型重算**：如果旧站或其他服务依赖「任意写入都会修正类型计数」，会少一次自愈机会。→ 重算条件覆盖类型变化和新建，其他情况不做；这是本 spec 明确的行为。
- **接口变更影响所有调用方**：repo 接口、mock 和 3 个调用点一起改；漏改会在编译期暴露，不会静默。
- **事务边界移到 ctrl**：写路径必须显式使用 `WithQuery(tx)`；漏用会退化为非事务写入，且编译期无法发现。→ 目前只有 `ctrl.UpdateSubjectCollection` 和 `ctrl.updateEpisodesCollectionTx` 两个入口，均在 `ctl.tx.Transaction` 内调用；测试覆盖同事务行为。
- **大 diff 难以 review**：按「文件拆分 → 领域命令 → repo 原语 + ctrl 事务 → 测试」拆成独立提交；文件拆分提交不改变行为。

## Migration Plan

1. 合并文件拆分提交（无行为变化）。
2. 合并领域命令 + repo 流程 + ctrl 改动，`task mock` 重新生成 mock，`task lint` 和 MySQL 回归测试通过后发布。
3. 回滚：直接回滚代码即可；数据库结构未变，已写入的标签关联和统计保持正确，无需数据迁移。

## Open Questions

- 生产库 `chii_subject_interests` 的唯一索引是否与测试库一致（可在发布前用 `SHOW CREATE TABLE` 确认）。
- 标签计数当前读的锁范围是否需要按标签热度限流（压测后再决定，不改变本 spec 的行为要求）。
