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
// along with this program. If not, see <https://www.gnu.org/licenses/>

package infra_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/bangumi/server/dal/dao"
	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/internal/collections"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/collections/infra"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/null"
	"github.com/bangumi/server/internal/pkg/serialize"
	"github.com/bangumi/server/internal/pkg/test"
	subject2 "github.com/bangumi/server/internal/subject"
)

func getRepo(t *testing.T) (collections.Repo, *query.Query) {
	t.Helper()
	q := test.GetQuery(t)

	repo, err := infra.NewMysqlRepo(q, zap.NewNop())
	require.NoError(t, err)

	return repo, q
}

func saveSubjectCollection(
	ctx context.Context, t *testing.T, q *query.Query, repo collections.Repo, userID model.UserID,
	subject model.Subject, at time.Time, ip string, update collections.SubjectUpdate, allowCreate bool,
) error {
	t.Helper()

	if err := update.Normalize(); err != nil {
		return err
	}

	return q.Transaction(func(tx *query.Query) error {
		r := repo.WithQuery(tx)

		before, created, err := r.LockSubjectCollection(ctx, userID, subject, allowCreate)
		if err != nil {
			return err
		}

		after := update.Apply(before)
		if update.Tags.Set {
			tags, affected, replaceErr := r.ReplaceSubjectTags(ctx, userID, subject, at, after.Tags)
			if replaceErr != nil {
				return replaceErr
			}
			after.Tags = tags

			if len(affected) != 0 {
				if refreshErr := r.RefreshSubjectTags(ctx, subject.ID, affected); refreshErr != nil {
					return refreshErr
				}
			}
		}

		_, err = r.SaveSubjectCollection(ctx, before, after, at, ip, created)
		return err
	})
}

func TestMysqlRepo_GetCollection(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const id model.UserID = 30000
	const subjectID model.SubjectID = 10000

	repo, q := getRepo(t)

	test.RunAndCleanup(t, func() {
		_, err := q.WithContext(context.Background()).SubjectCollection.
			Where(q.SubjectCollection.SubjectID.Eq(subjectID), q.SubjectCollection.UserID.Eq(id)).Delete()
		require.NoError(t, err)
	})

	err := q.WithContext(context.Background()).SubjectCollection.Create(&dao.SubjectCollection{
		UserID:    id,
		SubjectID: subjectID,
		Rate:      2,
		Type:      1,
	})
	require.NoError(t, err)

	c, err := repo.GetSubjectCollection(context.Background(), id, subjectID)
	require.NoError(t, err)

	require.Equal(t, uint8(2), c.Rate)
}

func TestMysqlRepo_CountSubjectCollections(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const id model.UserID = 31000
	// parallel problem

	repo, q := getRepo(t)
	test.RunAndCleanup(t, func() {
		_, err := q.SubjectCollection.
			WithContext(context.Background()).
			Where(q.SubjectCollection.UserID.Eq(id)).
			Delete()
		require.NoError(t, err)
	})

	for i := 0; i < 5; i++ {
		err := q.SubjectCollection.
			WithContext(context.Background()).
			Create(&dao.SubjectCollection{
				UserID:      id,
				Type:        2,
				SubjectID:   model.SubjectID(i + 100),
				SubjectType: model.SubjectTypeAnime,
				UpdatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	count, err := repo.CountSubjectCollections(context.Background(), id,
		model.SubjectTypeAll, collection.SubjectCollectionAll, true)
	require.NoError(t, err)
	require.EqualValues(t, 5, count)
}

func TestMysqlRepo_ListSubjectCollection(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const uid model.UserID = 32000

	repo, q := getRepo(t)

	var err error
	test.RunAndCleanup(t, func() {
		_, err = q.SubjectCollection.
			WithContext(context.Background()).
			Where(q.SubjectCollection.UserID.Eq(uid)).
			Delete()
		require.NoError(t, err)
	})

	data, err := repo.ListSubjectCollection(context.Background(), uid,
		model.SubjectTypeAll, collection.SubjectCollectionAll, true, 5, 0)
	require.NoError(t, err)
	require.Len(t, data, 0)

	for i := 0; i < 5; i++ {
		err = q.SubjectCollection.
			WithContext(context.Background()).
			Create(&dao.SubjectCollection{
				UserID:      uid,
				Type:        2,
				SubjectID:   model.SubjectID(100 + i),
				SubjectType: model.SubjectTypeAnime,
				UpdatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	for i := uint32(0); i < 2; i++ {
		err = q.SubjectCollection.
			WithContext(context.Background()).
			Create(&dao.SubjectCollection{
				UserID:      uid,
				Type:        2,
				SubjectID:   200 + i,
				SubjectType: model.SubjectTypeGame,
				UpdatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	getList := func(subjectType model.SubjectType) []collection.UserSubjectCollection {
		data, err = repo.ListSubjectCollection(context.Background(), uid,
			subjectType, collection.SubjectCollectionAll, true, 10, 0)
		require.NoError(t, err)
		return data
	}
	require.Len(t, getList(model.SubjectTypeAll), 7)
	require.Len(t, getList(model.SubjectTypeGame), 2)
	require.Len(t, getList(model.SubjectTypeAnime), 5)
	require.Len(t, getList(model.SubjectTypeBook), 0)
}

func TestMysqlRepo_GetEpisodeCollection(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const uid model.UserID = 33000
	const sid model.SubjectID = 11000

	repo, q := getRepo(t)
	table := q.SubjectCollection

	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.TODO()).Where(field.Or(table.SubjectID.Eq(sid), table.UserID.Eq(uid))).Delete()
		require.NoError(t, err)
	})

	now := time.Now()

	_, err := repo.UpdateEpisodeCollection(context.Background(),
		uid, sid, []model.EpisodeID{1, 2}, collection.EpisodeCollectionDone, now)
	require.NoError(t, err)

	ep, err := repo.GetSubjectEpisodesCollection(context.Background(), uid, sid)
	require.NoError(t, err)

	require.NotZero(t, len(ep))

	for id, item := range ep {
		require.NotZero(t, id)
		require.NotZero(t, item.ID)
		require.NotZero(t, item.Type)
	}
}

func TestMysqlRepo_UpdateOrCreateSubjectCollection(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 34000
	const sid model.SubjectID = 12000
	const subjectType = model.SubjectTypeMusic

	subject := model.Subject{ID: sid, TypeID: subjectType}

	repo, q := getRepo(t)
	table := q.SubjectCollection

	var r *dao.SubjectCollection

	err := q.Subject.WithContext(context.TODO()).Clauses(clause.OnConflict{DoNothing: true}).
		Where(q.Subject.ID.Eq(sid)).Create(&dao.Subject{ID: sid})
	require.NoError(t, err)

	err = q.SubjectField.WithContext(context.TODO()).Clauses(clause.OnConflict{DoNothing: true}).
		Where(q.Subject.ID.Eq(sid)).Create(&dao.SubjectField{Sid: sid, Tags: []byte("")})
	require.NoError(t, err)

	t.Cleanup(func() {
		lo.Must(q.Subject.WithContext(context.TODO()).Where(q.Subject.ID.Eq(sid)).Delete())
		lo.Must(q.SubjectField.WithContext(context.TODO()).Where(q.SubjectField.Sid.Eq(sid)).Delete())
	})

	test.RunAndCleanup(t, func() {
		lo.Must(q.TagList.WithContext(context.TODO()).Where(q.TagList.UID.Eq(uid), q.TagList.Mid.Eq(sid),
			q.TagList.Cat.Eq(model.TagCatSubject)).Delete())
		lo.Must(table.WithContext(context.TODO()).Where(field.Or(table.SubjectID.Eq(sid), table.UserID.Eq(uid))).Delete())
	})

	err = table.WithContext(context.Background()).Create(
		&dao.SubjectCollection{
			UserID: uid, SubjectID: sid + 1, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
		&dao.SubjectCollection{
			UserID: uid + 1, SubjectID: sid, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
	)
	require.NoError(t, err)

	now := time.Now()

	// DB 里没有数据
	_, err = table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.Error(t, err)

	// 创建
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, now, "",
		collections.SubjectUpdate{}, true)
	require.NoError(t, err)

	// DB 里有数据
	r, err = table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)
	require.EqualValues(t, now.Unix(), r.DoingTime)

	// 更新
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, now, "", collections.SubjectUpdate{
		Type:    null.New(collection.SubjectCollectionDropped),
		Comment: null.New("c"),
		Rate:    null.New(uint8(1)),
		Tags:    null.New([]string{"1", "2", "3"}),
	}, true)
	require.NoError(t, err)

	r, err = table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, now.Unix(), r.UpdatedTime)
	require.True(t, r.HasComment)
	require.Equal(t, "c", string(r.Comment))
	require.Equal(t, uint8(1), r.Rate)
	require.EqualValues(t, now.Unix(), r.DroppedTime)
	require.Zero(t, r.WishTime)
	require.EqualValues(t, now.Unix(), r.DoingTime)
	require.Zero(t, r.DoneTime)
	require.Zero(t, r.OnHoldTime)

	// When update to wish state
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, now, "", collections.SubjectUpdate{
		Type: null.New(collection.SubjectCollectionWish),
		Rate: null.New(uint8(1)),
	}, true)
	require.NoError(t, err)

	r, err = table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)
	require.Equal(t, uint8(0), r.Rate)

	// 确认不会影响到其他用户或 subject
	r, err = table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid+1), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, 8, r.Rate)

	r, err = table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid+1)).Take()
	require.NoError(t, err)

	require.EqualValues(t, 8, r.Rate)

	s, err := q.WithContext(context.Background()).Subject.Preload(q.Subject.Fields).Where(q.Subject.ID.Eq(sid)).First()
	require.NoError(t, err)

	tags, err := subject2.ParseTags(s.Fields.Tags)
	require.NoError(t, err)

	require.Len(t, tags, 3)
}

func TestMysqlRepo_UpdateSubjectCollection(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 35000
	const sid model.SubjectID = 13000
	const subjectType = model.SubjectTypeMusic

	subject := model.Subject{ID: sid, TypeID: subjectType}

	repo, q := getRepo(t)
	table := q.SubjectCollection

	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.TODO()).Where(field.Or(table.SubjectID.Eq(sid), table.UserID.Eq(uid))).Delete()
		require.NoError(t, err)
	})

	err := table.WithContext(context.Background()).Create(
		&dao.SubjectCollection{
			UserID: uid, SubjectID: sid, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
		&dao.SubjectCollection{
			UserID: uid, SubjectID: sid + 1, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
		&dao.SubjectCollection{
			UserID: uid + 1, SubjectID: sid, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
	)
	require.NoError(t, err)

	now := time.Now()

	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, now, "", collections.SubjectUpdate{
		Comment: null.New("c"),
		Rate:    null.New(uint8(1)),
		Type:    null.New(collection.SubjectCollectionDropped),
	}, false)
	require.NoError(t, err)

	r, err := table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, now.Unix(), r.UpdatedTime)
	require.True(t, r.HasComment)
	require.Equal(t, "c", string(r.Comment))
	require.Equal(t, uint8(1), r.Rate)
	require.EqualValues(t, now.Unix(), r.DroppedTime)
	require.Zero(t, r.WishTime)
	require.Zero(t, r.DoingTime)
	require.Zero(t, r.DoneTime)
	require.Zero(t, r.OnHoldTime)

	r, err = table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid+1), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, 8, r.Rate)

	r, err = table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid+1)).Take()
	require.NoError(t, err)

	require.EqualValues(t, 8, r.Rate)
}

func TestMysqlRepo_ReplaceSubjectCollectionTags(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid, otherUID model.UserID = 35100, 35101
	subject := model.Subject{ID: 13100, TypeID: model.SubjectTypeMusic}
	otherSubject := model.Subject{ID: 13101, TypeID: subject.TypeID}
	const a, b = "test-replace-a", "test-replace-b"

	repo, q := getRepo(t)
	ctx := context.Background()
	db := q.WithContext(ctx)
	tagIndex := db.TagIndex.Where(q.TagIndex.Cat.Eq(model.TagCatSubject),
		q.TagIndex.Type.Eq(subject.TypeID), q.TagIndex.Name.In(a, b)).WithContext(ctx)
	links := db.TagList.Where(q.TagList.Cat.Eq(model.TagCatSubject), q.TagList.UID.In(uid, otherUID)).WithContext(ctx)
	test.RunAndCleanup(t, func() {
		lo.Must(links.Where(q.TagList.Mid.In(subject.ID, otherSubject.ID)).Delete())
		lo.Must(tagIndex.Delete())
		lo.Must(db.SubjectCollection.Where(q.SubjectCollection.SubjectID.In(subject.ID, otherSubject.ID),
			q.SubjectCollection.UserID.In(uid, otherUID)).Delete())
		lo.Must(db.SubjectField.Where(q.SubjectField.Sid.In(subject.ID, otherSubject.ID)).Delete())
	})
	require.NoError(t, db.SubjectField.Create(
		&dao.SubjectField{Sid: subject.ID, Tags: []byte("")},
		&dao.SubjectField{Sid: otherSubject.ID, Tags: []byte("")},
	))

	setTags := func(tag string) collections.SubjectUpdate {
		return collections.SubjectUpdate{Tags: null.New([]string{tag})}
	}
	now := time.Now()
	err := saveSubjectCollection(ctx, t, q, repo, otherUID, otherSubject, now, "", setTags(b), true)
	require.NoError(t, err)
	err = saveSubjectCollection(ctx, t, q, repo, otherUID, subject, now, "", setTags(b), true)
	require.NoError(t, err)
	err = saveSubjectCollection(ctx, t, q, repo, uid, subject, now, "", setTags(a), true)
	require.NoError(t, err)
	err = saveSubjectCollection(ctx, t, q, repo, uid, subject, now.Add(time.Second), "", setTags(b), false)
	require.NoError(t, err)

	collect, err := repo.GetSubjectCollection(ctx, uid, subject.ID) //nolint:govet
	require.NoError(t, err)
	require.Equal(t, []string{b}, collect.Tags)

	index, err := tagIndex.Find()
	require.NoError(t, err)
	ids := lo.SliceToMap(index, func(tag *dao.TagIndex) (uint32, string) { return tag.ID, tag.Name })
	counts := lo.SliceToMap(index, func(tag *dao.TagIndex) (string, uint32) { return tag.Name, tag.Results })
	require.Equal(t, map[string]uint32{a: 0, b: 3}, counts)

	rows, err := links.Where(q.TagList.Mid.Eq(subject.ID)).Find()
	require.NoError(t, err)
	byUser := make(map[model.UserID][]string)
	for _, row := range rows {
		byUser[row.UID] = append(byUser[row.UID], ids[row.Tid])
	}
	require.Equal(t, map[model.UserID][]string{uid: {b}, otherUID: {b}}, byUser)

	row, err := db.SubjectField.Where(q.SubjectField.Sid.Eq(subject.ID)).Take()
	require.NoError(t, err)
	tags, err := subject2.ParseTags(row.Tags)
	require.NoError(t, err)
	require.Equal(t, []model.Tag{{Name: b, Count: 2, TotalCount: 3}}, tags)
}

func TestMysqlRepo_UpdateSubjectCollectionTagOrder(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 35200
	const sid model.SubjectID = 13200
	subject := model.Subject{ID: sid, TypeID: model.SubjectTypeMusic}
	repo, q := getRepo(t)
	db := q.WithContext(context.Background())

	test.RunAndCleanup(t, func() {
		lo.Must(db.TagList.Where(q.TagList.UID.Eq(uid), q.TagList.Mid.Eq(sid)).Delete())
		lo.Must(db.TagIndex.Where(q.TagIndex.Cat.Eq(model.TagCatSubject), q.TagIndex.Type.Eq(subject.TypeID),
			q.TagIndex.Name.In("order-b", "order-a")).Delete())
		lo.Must(db.SubjectCollection.Where(q.SubjectCollection.UserID.Eq(uid),
			q.SubjectCollection.SubjectID.Eq(sid)).Delete())
		lo.Must(db.SubjectField.Where(q.SubjectField.Sid.Eq(sid)).Delete())
	})
	require.NoError(t, db.SubjectField.Create(&dao.SubjectField{Sid: sid, Tags: []byte("")}))

	err := saveSubjectCollection(context.Background(), t, q, repo, uid, subject, time.Now(), "",
		collections.SubjectUpdate{Tags: null.New([]string{"order-b", "order-a"})}, true)
	require.NoError(t, err)

	collect, err := repo.GetSubjectCollection(context.Background(), uid, sid)
	require.NoError(t, err)
	require.Equal(t, []string{"order-b", "order-a"}, collect.Tags)

	// 未提交 tags 时保留原有顺序
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, time.Now(), "",
		collections.SubjectUpdate{Comment: null.New("keep order")}, false)
	require.NoError(t, err)

	collect, err = repo.GetSubjectCollection(context.Background(), uid, sid)
	require.NoError(t, err)
	require.Equal(t, []string{"order-b", "order-a"}, collect.Tags)

	// 显式 tags: [] 清空关联
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, time.Now(), "",
		collections.SubjectUpdate{Tags: null.New([]string{})}, false)
	require.NoError(t, err)

	collect, err = repo.GetSubjectCollection(context.Background(), uid, sid)
	require.NoError(t, err)
	require.Empty(t, collect.Tags)

	count, err := db.TagList.Where(q.TagList.UID.Eq(uid), q.TagList.Mid.Eq(sid)).Count()
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestMysqlRepo_UpdateSubjectCollectionFailureRollsBackTags(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 35201
	const sid model.SubjectID = 13201
	subject := model.Subject{ID: sid, TypeID: model.SubjectTypeMusic}
	repo, q := getRepo(t)
	db := q.WithContext(context.Background())

	var mode struct {
		Mode string
	}
	require.NoError(t, q.DB().WithContext(context.Background()).Raw("select @@sql_mode as mode").Scan(&mode).Error)
	if !strings.Contains(strings.ToUpper(mode.Mode), "STRICT") {
		t.Skip("mysql is not in strict mode")
	}

	test.RunAndCleanup(t, func() {
		lo.Must(db.TagList.Where(q.TagList.UID.Eq(uid), q.TagList.Mid.Eq(sid)).Delete())
		lo.Must(db.TagIndex.Where(q.TagIndex.Cat.Eq(model.TagCatSubject), q.TagIndex.Type.Eq(subject.TypeID),
			q.TagIndex.Name.In("rollback-old", "rollback-new")).Delete())
		lo.Must(db.SubjectCollection.Where(q.SubjectCollection.UserID.Eq(uid),
			q.SubjectCollection.SubjectID.Eq(sid)).Delete())
		lo.Must(db.SubjectField.Where(q.SubjectField.Sid.Eq(sid)).Delete())
	})
	require.NoError(t, db.SubjectField.Create(&dao.SubjectField{Sid: sid, Tags: []byte("")}))

	err := saveSubjectCollection(context.Background(), t, q, repo, uid, subject, time.Now(), "",
		collections.SubjectUpdate{Tags: null.New([]string{"rollback-old"})}, true)
	require.NoError(t, err)

	// IP 超过 char(15)，保存收藏行失败，已经替换的标签关联需要一起回滚
	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, time.Now(),
		strings.Repeat("1", 16), collections.SubjectUpdate{Tags: null.New([]string{"rollback-new"})}, false)
	require.Error(t, err)

	collect, err := repo.GetSubjectCollection(context.Background(), uid, sid)
	require.NoError(t, err)
	require.Equal(t, []string{"rollback-old"}, collect.Tags)
}

func TestMysqlRepo_UpdateSubjectCollectionType(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 36000
	const sid model.SubjectID = 14000
	const subjectType = model.SubjectTypeBook

	subject := model.Subject{ID: sid, TypeID: subjectType}

	repo, q := getRepo(t)
	table := q.SubjectCollection

	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.TODO()).Where(field.Or(table.SubjectID.Eq(sid), table.UserID.Eq(uid))).Delete()
		require.NoError(t, err)
	})

	err := table.WithContext(context.Background()).Create(
		&dao.SubjectCollection{
			UserID: uid, SubjectID: sid, Rate: 8, Type: uint8(collection.SubjectCollectionDoing),
		},
	)
	require.NoError(t, err)

	now := time.Now()

	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, now, "",
		collections.SubjectUpdate{Type: null.New(collection.SubjectCollectionDropped)}, false)
	require.NoError(t, err)

	r, err := table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, uint32(now.Unix()), r.DroppedTime)
	require.Zero(t, r.WishTime)
	require.Zero(t, r.DoingTime)
	require.Zero(t, r.DoneTime)
	require.Zero(t, r.OnHoldTime)

	t2 := now.Add(time.Duration(10) * time.Second)

	err = saveSubjectCollection(context.Background(), t, q, repo, uid, subject, t2, "",
		collections.SubjectUpdate{Type: null.New(collection.SubjectCollectionDoing)}, false)
	require.NoError(t, err)

	r, err = table.WithContext(context.TODO()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, uint32(now.Unix()), r.DroppedTime)
	require.EqualValues(t, uint32(t2.Unix()), r.DoingTime)
	require.Zero(t, r.WishTime)
	require.Zero(t, r.DoneTime)
	require.Zero(t, r.OnHoldTime)
}

func TestMysqlRepo_UpdateEpisodeCollection(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 37000
	const sid model.SubjectID = 15000

	repo, q := getRepo(t)
	table := q.EpCollection
	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Delete()
		require.NoError(t, err)
	})

	err := table.WithContext(context.TODO()).Create(&dao.EpCollection{
		UserID:    uid,
		SubjectID: sid,
		Status:    []byte("a:0:{}"),
	})
	require.NoError(t, err)

	now := time.Now()

	_, err = repo.UpdateEpisodeCollection(context.Background(),
		uid, sid, []model.EpisodeID{1, 2}, collection.EpisodeCollectionDone, now)
	require.NoError(t, err)

	r, err := table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	require.EqualValues(t, now.Unix(), r.UpdatedTime)

	var m map[uint32]struct {
		Type int `php:"type" json:"type"`
	}
	require.NoError(t, serialize.Decode(r.Status, &m))
	require.Len(t, m, 2)
	require.Contains(t, m, uint32(1))
	require.EqualValues(t, collection.EpisodeCollectionDone, m[1].Type)
	require.Contains(t, m, uint32(2))
	require.EqualValues(t, collection.EpisodeCollectionDone, m[2].Type)

	// testing remove episode collection
	_, err = repo.UpdateEpisodeCollection(context.Background(),
		uid, sid, []model.EpisodeID{1, 2}, collection.EpisodeCollectionNone, now)
	require.NoError(t, err)

	r, err = table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	var m2 map[uint32]struct {
		Type int `php:"type"`
	}
	require.NoError(t, serialize.Decode(r.Status, &m2))
	require.Len(t, m2, 0)
}

// 旧站的条目收藏只会创建条目收藏条目，章节收藏纪录是用到时才创建的。
// 这个测试是针对这种情况
func TestMysqlRepo_UpdateEpisodeCollection_create_ep_status(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 38000
	const sid model.SubjectID = 16000

	repo, q := getRepo(t)
	table := q.EpCollection
	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Delete()
		require.NoError(t, err)
	})

	now := time.Now()

	_, err := repo.UpdateEpisodeCollection(context.Background(),
		uid, sid, []model.EpisodeID{1, 2}, collection.EpisodeCollectionDone, now)
	require.NoError(t, err)

	r, err := table.WithContext(context.Background()).Where(table.SubjectID.Eq(sid), table.UserID.Eq(uid)).Take()
	require.NoError(t, err)

	var m map[uint32]struct {
		Type int `php:"type"`
	}
	require.NoError(t, serialize.Decode(r.Status, &m))
	require.Len(t, m, 2)
	require.Contains(t, m, uint32(1))
	require.EqualValues(t, collection.EpisodeCollectionDone, m[1].Type)
	require.Contains(t, m, uint32(2))
	require.EqualValues(t, collection.EpisodeCollectionDone, m[2].Type)
}

func TestMysqlRepo_GetPersonCollect(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 39000
	const cat = "prsn"
	const mid model.PersonID = 12000

	repo, q := getRepo(t)
	test.RunAndCleanup(t, func() {
		_, err := q.PersonCollect.WithContext(context.TODO()).Where(q.PersonCollect.UserID.Eq(uid)).Delete()
		require.NoError(t, err)
	})

	err := q.PersonCollect.WithContext(context.Background()).Create(&dao.PersonCollect{
		UserID:      uid,
		Category:    cat,
		TargetID:    mid,
		CreatedTime: uint32(time.Now().Unix()),
	})
	require.NoError(t, err)

	r, err := repo.GetPersonCollection(context.Background(), uid, cat, mid)
	require.NoError(t, err)
	require.Equal(t, uid, r.UserID)
	require.Equal(t, mid, r.TargetID)
	require.Equal(t, cat, r.Category)
}

func TestMysqlRepo_AddPersonCollect(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 40000
	const cat = "prsn"
	const mid model.PersonID = 13000
	const collects uint32 = 10

	repo, q := getRepo(t)
	table := q.PersonCollect
	test.RunAndCleanup(t, func() {
		_, err := table.WithContext(context.TODO()).Where(table.UserID.Eq(uid)).Delete()
		require.NoError(t, err)
		_, err = q.Person.WithContext(context.TODO()).Where(q.Person.ID.Eq(mid)).Delete()
		require.NoError(t, err)
	})

	err := q.Person.WithContext(context.Background()).Create(&dao.Person{
		ID:       mid,
		Collects: collects,
	})
	require.NoError(t, err)

	err = repo.AddPersonCollection(context.Background(), uid, cat, mid)
	require.NoError(t, err)

	r, err := table.WithContext(context.TODO()).Where(table.UserID.Eq(uid)).Take()
	require.NoError(t, err)
	require.NotZero(t, r.ID)

	p, err := q.Person.WithContext(context.Background()).Where(q.Person.ID.Eq(mid)).Take()
	require.NoError(t, err)
	require.Equal(t, collects+1, p.Collects)
}

func TestMysqlRepo_RemovePersonCollect(t *testing.T) {
	test.RequireEnv(t, test.EnvMysql)
	t.Parallel()

	const uid model.UserID = 41000
	const cat = "prsn"
	const mid model.PersonID = 14000
	const collects uint32 = 10

	repo, q := getRepo(t)
	test.RunAndCleanup(t, func() {
		_, err := q.PersonCollect.WithContext(context.TODO()).Where(q.PersonCollect.UserID.Eq(uid)).Delete()
		require.NoError(t, err)
		_, err = q.Person.WithContext(context.TODO()).Where(q.Person.ID.Eq(mid)).Delete()
		require.NoError(t, err)
	})

	err := q.Person.WithContext(context.Background()).Create(&dao.Person{
		ID:       mid,
		Collects: collects,
	})
	require.NoError(t, err)
	err = q.PersonCollect.WithContext(context.Background()).Create(&dao.PersonCollect{
		UserID:      uid,
		Category:    cat,
		TargetID:    mid,
		CreatedTime: uint32(time.Now().Unix()),
	})
	require.NoError(t, err)

	r, err := q.PersonCollect.WithContext(context.TODO()).Where(q.PersonCollect.UserID.Eq(uid)).Take()
	require.NoError(t, err)
	require.NotZero(t, r.ID)

	err = repo.RemovePersonCollection(context.Background(), uid, cat, mid)
	require.NoError(t, err)

	_, err = q.PersonCollect.WithContext(context.TODO()).Where(q.PersonCollect.UserID.Eq(uid)).Take()
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	p, err := q.Person.WithContext(context.Background()).Where(q.Person.ID.Eq(mid)).Take()
	require.NoError(t, err)
	require.Equal(t, collects-1, p.Collects)
}

func TestMysqlRepo_CountPersonCollections(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const uid model.UserID = 42000
	const cat = "prsn"

	repo, q := getRepo(t)
	test.RunAndCleanup(t, func() {
		_, err := q.PersonCollect.
			WithContext(context.Background()).
			Where(q.PersonCollect.UserID.Eq(uid)).
			Delete()
		require.NoError(t, err)
	})

	for i := 0; i < 5; i++ {
		err := q.PersonCollect.
			WithContext(context.Background()).
			Create(&dao.PersonCollect{
				UserID:      uid,
				TargetID:    model.PersonID(i + 100),
				Category:    cat,
				CreatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	count, err := repo.CountPersonCollections(context.Background(), uid, cat)
	require.NoError(t, err)
	require.EqualValues(t, 5, count)
}

func TestMysqlRepo_ListPersonCollection(t *testing.T) {
	t.Parallel()
	test.RequireEnv(t, test.EnvMysql)

	const uid model.UserID = 43000
	const cat = "prsn"

	repo, q := getRepo(t)

	var err error
	test.RunAndCleanup(t, func() {
		_, err = q.PersonCollect.
			WithContext(context.Background()).
			Where(q.PersonCollect.UserID.Eq(uid)).
			Delete()
		require.NoError(t, err)
	})

	data, err := repo.ListPersonCollection(context.Background(), uid, collection.PersonCollectCategory(cat), 5, 0)
	require.NoError(t, err)
	require.Len(t, data, 0)

	for i := 0; i < 5; i++ {
		err = q.PersonCollect.
			WithContext(context.Background()).
			Create(&dao.PersonCollect{
				UserID:      uid,
				TargetID:    model.PersonID(i + 100),
				Category:    cat,
				CreatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	for i := 0; i < 2; i++ {
		err = q.PersonCollect.
			WithContext(context.Background()).
			Create(&dao.PersonCollect{
				UserID:      uid,
				TargetID:    model.PersonID(i + 200),
				Category:    cat,
				CreatedTime: uint32(time.Now().Unix()),
			})
		require.NoError(t, err)
	}

	data, err = repo.ListPersonCollection(context.Background(), uid, collection.PersonCollectCategory(cat), 5, 0)
	require.NoError(t, err)
	require.Len(t, data, 5)
}
