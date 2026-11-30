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
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/trim21/errgo"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/bangumi/server/dal/dao"
	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/dal/utiltype"
	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/collections"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/gstr"
)

func lockSubjectCollection(
	ctx context.Context, tx *query.Query, userID model.UserID, subject model.Subject, allowCreate bool,
) (*dao.SubjectCollection, bool, error) {
	if allowCreate {
		obj := &dao.SubjectCollection{
			SubjectID:   subject.ID,
			SubjectType: subject.TypeID,
			UserID:      userID,
			Type:        uint8(collection.SubjectCollectionDoing),
		}
		// 键冲突时保留现有收藏。MySQL 驱动按实际变更计数，原值写回计为零行。
		result := tx.DB().WithContext(ctx).Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]any{"interest_id": gorm.Expr("interest_id")}),
		}).Create(obj)
		if result.Error != nil {
			return nil, false, errgo.Wrap(result.Error, "ensure subject collection")
		}
		if result.RowsAffected == 1 {
			return obj, true, nil
		}
	}

	obj, err := tx.SubjectCollection.WithContext(ctx).
		Where(tx.SubjectCollection.UserID.Eq(userID), tx.SubjectCollection.SubjectID.Eq(subject.ID)).
		Clauses(clause.Locking{Strength: "UPDATE"}).Take()
	if err != nil {
		err = gerr.WrapGormError(err)
		if errors.Is(err, gerr.ErrNotFound) {
			return nil, false, gerr.ErrSubjectNotCollected
		}
		return nil, false, errgo.Wrap(err, "lock subject collection")
	}

	return obj, false, nil
}

func (r mysqlRepo) LockSubjectCollection(
	ctx context.Context, userID model.UserID, subject model.Subject, allowCreate bool,
) (collections.SubjectState, bool, error) {
	obj, created, err := lockSubjectCollection(ctx, r.q, userID, subject, allowCreate)
	if err != nil {
		return collections.SubjectState{}, false, errgo.Trace(err)
	}

	return subjectStateFromDAO(obj), created, nil
}

func subjectStateFromDAO(obj *dao.SubjectCollection) collections.SubjectState {
	return collections.SubjectState{
		ID:          uint64(obj.ID),
		SubjectID:   obj.SubjectID,
		SubjectType: obj.SubjectType,
		Type:        collection.SubjectCollection(obj.Type),
		Rate:        obj.Rate,
		Privacy:     collection.CollectPrivacy(obj.Private),
		Comment:     obj.Comment.String(),
		HasComment:  obj.HasComment,
		Tags:        gstr.Split(obj.Tag, " "),
		VolStatus:   obj.VolStatus,
		EpStatus:    obj.EpStatus,
	}
}

func (r mysqlRepo) SaveSubjectCollection(
	ctx context.Context, before, after collections.SubjectState,
	at time.Time, ip string, created bool,
) (collection.UserSubjectCollection, error) {
	collect := r.q.SubjectCollection
	updates := []field.AssignExpr{
		collect.Type.Value(uint8(after.Type)),
		collect.Rate.Value(after.Rate),
		collect.Private.Value(uint8(after.Privacy)),
		collect.Comment.Value(utiltype.HTMLEscapedString(after.Comment)),
		collect.HasComment.Value(after.HasComment),
		collect.Tag.Value(strings.Join(after.Tags, " ")),
		collect.EpStatus.Value(after.EpStatus),
		collect.VolStatus.Value(after.VolStatus),
		collect.UpdatedTime.Value(uint32(at.Unix())),
	}

	if created || after.Type != before.Type {
		switch after.Type {
		case collection.SubjectCollectionWish:
			updates = append(updates, collect.WishTime.Value(uint32(at.Unix())))
		case collection.SubjectCollectionDone:
			updates = append(updates, collect.DoneTime.Value(uint32(at.Unix())))
		case collection.SubjectCollectionDoing:
			updates = append(updates, collect.DoingTime.Value(uint32(at.Unix())))
		case collection.SubjectCollectionDropped:
			updates = append(updates, collect.DroppedTime.Value(uint32(at.Unix())))
		case collection.SubjectCollectionOnHold:
			updates = append(updates, collect.OnHoldTime.Value(uint32(at.Unix())))
		default:
			return collection.UserSubjectCollection{}, errgo.Wrap(gerr.ErrInput,
				fmt.Sprintln("invalid subject collection type", after.Type))
		}
	}

	if ip != "" {
		updates = append(updates, collect.LastUpdateIP.Value(ip))
		if created {
			updates = append(updates, collect.CreateIP.Value(ip))
		}
	}

	_, err := collect.WithContext(ctx).
		Where(collect.ID.Eq(uint32(after.ID))).UpdateSimple(updates...)
	if err != nil {
		return collection.UserSubjectCollection{}, errgo.Wrap(err, "update subject collection")
	}

	return collection.UserSubjectCollection{
		ID:          after.ID,
		UpdatedAt:   time.Unix(at.Unix(), 0),
		Comment:     after.Comment,
		Tags:        after.Tags,
		VolStatus:   after.VolStatus,
		EpStatus:    after.EpStatus,
		SubjectID:   after.SubjectID,
		SubjectType: after.SubjectType,
		Rate:        after.Rate,
		Type:        after.Type,
		Private:     after.Privacy != collection.CollectPrivacyNone,
	}, nil
}

func (r mysqlRepo) CountSubjectCollections(
	ctx context.Context,
	userID model.UserID,
	subjectType model.SubjectType,
	collectionType collection.SubjectCollection,
	showPrivate bool,
) (int64, error) {
	q := r.q.SubjectCollection.WithContext(ctx).
		Where(r.q.SubjectCollection.UserID.Eq(userID),
			r.q.SubjectCollection.Type.Neq(0),
		)

	if subjectType != model.SubjectTypeAll {
		q = q.Where(r.q.SubjectCollection.SubjectType.Eq(subjectType))
	}

	if collectionType != collection.SubjectCollectionAll {
		q = q.Where(r.q.SubjectCollection.Type.Eq(uint8(collectionType)))
	}

	if !showPrivate {
		q = q.Where(r.q.SubjectCollection.Private.Eq(uint8(collection.CollectPrivacyNone)))
	}

	c, err := q.Count()
	if err != nil {
		return 0, errgo.Wrap(err, "dal")
	}

	return c, nil
}

func (r mysqlRepo) ListSubjectCollection(
	ctx context.Context,
	userID model.UserID,
	subjectType model.SubjectType,
	collectionType collection.SubjectCollection,
	showPrivate bool,
	limit, offset int,
) ([]collection.UserSubjectCollection, error) {
	q := r.q.SubjectCollection.WithContext(ctx).
		Order(r.q.SubjectCollection.UpdatedTime.Desc()).
		Where(
			r.q.SubjectCollection.UserID.Eq(userID),
			r.q.SubjectCollection.Type.Neq(0),
		).Limit(limit).Offset(offset)

	if subjectType != model.SubjectTypeAll {
		q = q.Where(r.q.SubjectCollection.SubjectType.Eq(subjectType))
	}

	if collectionType != collection.SubjectCollectionAll {
		q = q.Where(r.q.SubjectCollection.Type.Eq(uint8(collectionType)))
	}

	if !showPrivate {
		q = q.Where(r.q.SubjectCollection.Private.Eq(uint8(collection.CollectPrivacyNone)))
	}

	collections, err := q.Find()
	if err != nil {
		return nil, errgo.Wrap(err, "dal")
	}

	var results = make([]collection.UserSubjectCollection, len(collections))
	for i, c := range collections {
		results[i] = collection.UserSubjectCollection{
			UpdatedAt:   time.Unix(int64(c.UpdatedTime), 0),
			Comment:     string(c.Comment),
			Tags:        gstr.Split(c.Tag, " "),
			SubjectType: c.SubjectType,
			Rate:        c.Rate,
			SubjectID:   c.SubjectID,
			EpStatus:    c.EpStatus,
			VolStatus:   c.VolStatus,
			Type:        collection.SubjectCollection(c.Type),
			Private:     collection.CollectPrivacy(c.Private) != collection.CollectPrivacyNone,
		}
	}

	return results, nil
}

func (r mysqlRepo) GetSubjectCollection(
	ctx context.Context, userID model.UserID, subjectID model.SubjectID,
) (collection.UserSubjectCollection, error) {
	c, err := r.q.SubjectCollection.WithContext(ctx).
		Where(
			r.q.SubjectCollection.UserID.Eq(userID),
			r.q.SubjectCollection.SubjectID.Eq(subjectID),
			r.q.SubjectCollection.Type.Neq(0),
		).Take()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return collection.UserSubjectCollection{}, gerr.ErrSubjectNotCollected
		}

		return collection.UserSubjectCollection{}, errgo.Wrap(err, "dal")
	}

	return collection.UserSubjectCollection{
		ID:          uint64(c.ID),
		UpdatedAt:   time.Unix(int64(c.UpdatedTime), 0),
		Comment:     string(c.Comment),
		Tags:        gstr.Split(c.Tag, " "),
		SubjectType: c.SubjectType,
		Rate:        c.Rate,
		SubjectID:   c.SubjectID,
		EpStatus:    c.EpStatus,
		VolStatus:   c.VolStatus,
		Type:        collection.SubjectCollection(c.Type),
		Private:     collection.CollectPrivacy(c.Private) != collection.CollectPrivacyNone,
	}, nil
}

func (r mysqlRepo) RefreshSubjectCollectionCount(ctx context.Context, subjectID model.SubjectID) error {
	var counts []struct {
		Type  uint8  `gorm:"type"`
		Total uint32 `gorm:"total"`
	}

	return r.q.Transaction(func(tx *query.Query) error {
		err := tx.DB().WithContext(ctx).Raw(`
			select interest_type as type, count(interest_type) as total
			  from chii_subject_interests
				where interest_subject_id = ? and interest_type != 0
			group by interest_type
		`, subjectID).Scan(&counts).Error
		if err != nil {
			return errgo.Wrap(err, "dal")
		}

		var updater = make([]field.AssignExpr, 0, 5)
		for _, count := range counts {
			switch collection.SubjectCollection(count.Type) {
			case collection.SubjectCollectionAll:
				continue

			case collection.SubjectCollectionDropped:
				updater = append(updater, r.q.Subject.Dropped.Value(count.Total))

			case collection.SubjectCollectionWish:
				updater = append(updater, r.q.Subject.Wish.Value(count.Total))

			case collection.SubjectCollectionDoing:
				updater = append(updater, r.q.Subject.Doing.Value(count.Total))

			case collection.SubjectCollectionOnHold:
				updater = append(updater, r.q.Subject.OnHold.Value(count.Total))

			case collection.SubjectCollectionDone:
				updater = append(updater, r.q.Subject.Done.Value(count.Total))
			}
		}

		_, err = tx.Subject.WithContext(ctx).Where(r.q.Subject.ID.Eq(subjectID)).UpdateSimple(updater...)
		if err != nil {
			return errgo.Wrap(err, "dal")
		}

		return nil
	})
}

//nolint:mnd,gocyclo
func (r mysqlRepo) RefreshSubjectRateCount(
	ctx context.Context, subjectID model.SubjectID, before uint8, after uint8,
) error {
	return r.q.Transaction(func(tx *query.Query) error {
		var counts = make(map[uint8]uint32, 2)

		for _, rate := range []uint8{before, after} {
			var count uint32
			if rate != 0 {
				err := tx.DB().WithContext(ctx).Raw(`
			select count(*) from chii_subject_interests
			where interest_subject_id = ? and interest_private = 0 and interest_rate = ?
		`, subjectID, rate).Scan(&count).Error
				if err != nil {
					return errgo.Wrap(err, "dal")
				}

				counts[rate] = count
			}
		}

		var updater = make([]field.AssignExpr, 0, 2)
		for rate, total := range counts {
			switch rate {
			case 0:
				continue
			case 1:
				updater = append(updater, tx.SubjectField.Rate1.Value(total))
			case 2:
				updater = append(updater, tx.SubjectField.Rate2.Value(total))
			case 3:
				updater = append(updater, tx.SubjectField.Rate3.Value(total))
			case 4:
				updater = append(updater, tx.SubjectField.Rate4.Value(total))
			case 5:
				updater = append(updater, tx.SubjectField.Rate5.Value(total))
			case 6:
				updater = append(updater, tx.SubjectField.Rate6.Value(total))
			case 7:
				updater = append(updater, tx.SubjectField.Rate7.Value(total))
			case 8:
				updater = append(updater, tx.SubjectField.Rate8.Value(total))
			case 9:
				updater = append(updater, tx.SubjectField.Rate9.Value(total))
			case 10:
				updater = append(updater, tx.SubjectField.Rate10.Value(total))
			}
		}

		_, err := tx.SubjectField.WithContext(ctx).Where(r.q.SubjectField.Sid.Eq(subjectID)).UpdateSimple(updater...)
		if err != nil {
			return errgo.Wrap(err, "dal")
		}

		return nil
	})
}
