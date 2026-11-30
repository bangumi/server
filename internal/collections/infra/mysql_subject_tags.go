// SPDX-License-Identifier: AGPL-3.0-only
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, version 3.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.
// See the GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>

package infra

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/samber/lo"
	"github.com/trim21/errgo"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/bangumi/server/dal/dao"
	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/dam"
	"github.com/bangumi/server/internal/pkg/generic/slice"
	"github.com/bangumi/server/internal/pkg/serialize"
	"github.com/bangumi/server/internal/subject"
)

type collectionTags struct {
	log *zap.Logger
}

func (r mysqlRepo) ReplaceSubjectTags(
	ctx context.Context, userID model.UserID, subject model.Subject, at time.Time, tags []string,
) ([]string, []uint32, error) {
	return r.tags.replace(ctx, r.q, userID, subject, at, tags)
}

func (r mysqlRepo) RefreshSubjectTags(ctx context.Context, subjectID model.SubjectID, affected []uint32) error {
	return r.tags.refresh(ctx, r.q, subjectID, affected)
}

type tagLink struct {
	TagID uint32 `gorm:"column:tlt_tid"`
}

// replace 用 names 替换用户在该条目上的标签关联，返回按输入顺序排列的标签名和受影响的标签 ID。
// 锁顺序：chii_subject_interests（调用方已持有）→ chii_subject_fields → chii_tag_neue_index。
func (t collectionTags) replace(
	ctx context.Context,
	tx *query.Query,
	userID model.UserID,
	subject model.Subject,
	at time.Time,
	names []string,
) ([]string, []uint32, error) {
	// chii_subject_fields.field_tags 是派生缓存，这一行同时充当同条目标签写入的互斥量。
	if _, err := tx.SubjectField.WithContext(ctx).Select(tx.SubjectField.Sid).
		Where(tx.SubjectField.Sid.Eq(subject.ID)).Clauses(clause.Locking{Strength: "UPDATE"}).Find(); err != nil {
		return nil, nil, errgo.Wrap(err, "lock subject field")
	}

	tags, err := t.resolve(ctx, tx, subject.TypeID, at, names)
	if err != nil {
		return nil, nil, errgo.Trace(err)
	}

	links := tx.TagList.WithContext(ctx).Where(
		tx.TagList.UID.Eq(userID), tx.TagList.Mid.Eq(subject.ID),
		tx.TagList.Cat.Eq(model.TagCatSubject),
	).Session(&gorm.Session{})
	oldLinks, err := links.Select(tx.TagList.Tid).Find()
	if err != nil {
		return nil, nil, errgo.Wrap(err, "read collection tag links")
	}
	oldIDs := lo.Map(oldLinks, func(link *dao.TagList, _ int) uint32 { return link.Tid })
	newIDs := lo.Map(tags, func(tag *dao.TagIndex, _ int) uint32 { return tag.ID })
	sanitized := slice.Map(tags, func(tag *dao.TagIndex) string { return tag.Name })
	if sameTagIDs(oldIDs, newIDs) {
		return sanitized, nil, nil
	}

	if len(oldIDs) != 0 {
		if _, err := links.Delete(); err != nil {
			return nil, nil, errgo.Wrap(err, "delete collection tag links")
		}
	}
	if len(newIDs) != 0 {
		rows := lo.Map(newIDs, func(id uint32, _ int) *dao.TagList {
			return &dao.TagList{
				Tid:         id,
				UID:         userID,
				Cat:         model.TagCatSubject,
				Type:        subject.TypeID,
				Mid:         subject.ID,
				CreatedTime: uint32(at.Unix()),
			}
		})
		if err := tx.TagList.WithContext(ctx).Create(rows...); err != nil {
			return nil, nil, errgo.Wrap(err, "insert collection tag links")
		}
	}
	return sanitized, lo.Uniq(append(oldIDs, newIDs...)), nil
}

func sameTagIDs(a, b []uint32) bool {
	a = slices.Clone(a)
	b = slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func (t collectionTags) refresh(
	ctx context.Context, tx *query.Query, subjectID model.SubjectID, affected []uint32,
) error {
	if err := t.recount(ctx, tx, affected); err != nil {
		return errgo.Trace(err)
	}
	if err := t.rewriteSubjectFieldTags(ctx, tx, subjectID); err != nil {
		return errgo.Trace(err)
	}
	return nil
}

func (t collectionTags) recount(ctx context.Context, tx *query.Query, affected []uint32) error {
	// 先锁标签索引行，串行化同一标签的计数刷新。
	if _, err := tx.TagIndex.WithContext(ctx).Select(tx.TagIndex.ID).
		Where(tx.TagIndex.Cat.Eq(model.TagCatSubject), tx.TagIndex.ID.In(affected...)).
		Clauses(clause.Locking{Strength: "UPDATE"}).Find(); err != nil {
		return errgo.Wrap(err, "lock tag index")
	}

	// FOR UPDATE 是当前读，能读到其他事务已提交的关联，避免使用事务开始时的快照。
	// MySQL 不支持 GROUP BY 与 FOR UPDATE 一起使用，因此锁住关联行后在 Go 里计数。
	var links []tagLink
	if err := tx.DB().WithContext(ctx).Raw(`
		select tlt_tid
		  from chii_tag_neue_list
		 where tlt_cat = ? and tlt_tid in ?
		 for update
	`, model.TagCatSubject, affected).Scan(&links).Error; err != nil {
		return errgo.Wrap(err, "read tag links")
	}

	total := make(map[uint32]uint32, len(affected))
	for _, link := range links {
		total[link.TagID]++
	}
	for _, id := range affected {
		if _, err := tx.TagIndex.WithContext(ctx).Where(tx.TagIndex.ID.Eq(id)).
			UpdateSimple(tx.TagIndex.Results.Value(total[id])); err != nil {
			return errgo.Wrap(err, "update tag count")
		}
	}

	return nil
}

func (t collectionTags) rewriteSubjectFieldTags(
	ctx context.Context, tx *query.Query, subjectID model.SubjectID,
) error {
	tagList, err := tx.TagList.WithContext(ctx).Preload(tx.TagList.Tag).
		Where(tx.TagList.Cat.Eq(model.TagCatSubject), tx.TagList.Mid.Eq(subjectID)).Find()
	if err != nil {
		return errgo.Trace(err)
	}

	var count = make(map[string]uint)
	var countMap = make(map[string]uint)

	for _, tag := range tagList {
		if !dam.ValidateTag(tag.Tag.Name) {
			continue
		}

		count[tag.Tag.Name]++
		countMap[tag.Tag.Name] = uint(tag.Tag.Results)
	}

	var phpTags = make([]subject.Tag, 0, len(count))

	for name, c := range count {
		phpTags = append(phpTags, subject.Tag{
			Name:       lo.ToPtr(name),
			Count:      c,
			TotalCount: countMap[name],
		})
	}

	slices.SortFunc(phpTags, func(a, b subject.Tag) int {
		return -cmp.Compare(a.Count, b.Count)
	})

	newTag, err := serialize.Encode(lo.Slice(phpTags, 0, 30)) //nolint:mnd
	if err != nil {
		return errgo.Wrap(err, "php.Marshal")
	}

	_, err = tx.SubjectField.WithContext(ctx).Where(tx.SubjectField.Sid.Eq(subjectID)).
		UpdateSimple(tx.SubjectField.Tags.Value(newTag))

	return errgo.Wrap(err, "failed to update subject field")
}

//nolint:funlen
func (t collectionTags) resolve(
	ctx context.Context,
	tx *query.Query,
	subjectType model.SubjectType,
	at time.Time,
	names []string,
) ([]*dao.TagIndex, error) {
	if len(names) == 0 {
		return nil, nil
	}
	names = lo.UniqBy(names, strings.ToLower)
	tagIndex := tx.TagIndex.WithContext(ctx)
	find := func() (map[string]*dao.TagIndex, error) {
		tags, err := tagIndex.
			Where(tx.TagIndex.Name.In(names...), tx.TagIndex.Cat.Eq(model.TagCatSubject),
				tx.TagIndex.Type.Eq(subjectType)).Order(tx.TagIndex.ID.Asc()).Find()
		if err != nil {
			return nil, err
		}
		byName := make(map[string]*dao.TagIndex, len(tags))
		for _, tag := range tags {
			key := strings.ToLower(tag.Name)
			if byName[key] == nil {
				byName[key] = tag
			}
		}
		return byName, nil
	}

	byName, err := find()
	if err != nil {
		return nil, errgo.Wrap(err, "find subject tags")
	}

	missingTags := lo.Filter(names, func(name string, _ int) bool { return byName[strings.ToLower(name)] == nil })

	if len(missingTags) > 0 {
		t.log.Info("create missing tags", zap.Strings("missing_tags", missingTags))
		err = tagIndex.Create(lo.Map(missingTags, func(item string, _ int) *dao.TagIndex {
			return &dao.TagIndex{
				Name:        item,
				Cat:         model.TagCatSubject,
				Type:        subjectType,
				Results:     1,
				CreatedTime: uint32(at.Unix()),
				UpdatedTime: uint32(at.Unix()),
			}
		})...)

		if err != nil {
			return nil, errgo.Wrap(err, "create subject tags")
		}
		byName, err = find()
		if err != nil {
			return nil, errgo.Wrap(err, "find subject tags after creation")
		}
	}
	// SQL 可能把 cafe 和 café 都查出来，这里只取请求中匹配的标签。
	tags := slice.MapFilter(names, func(name string) (*dao.TagIndex, bool) {
		tag := byName[strings.ToLower(name)]
		return tag, tag != nil
	})
	if len(tags) != len(names) {
		return nil, errgo.Wrap(gerr.ErrInvalidData,
			fmt.Sprintf("resolve subject tags %q: matched %d of %d names", names, len(tags), len(names)))
	}
	return tags, nil
}
