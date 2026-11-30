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

package ctrl

import (
	"context"
	"time"

	"github.com/samber/lo"
	"github.com/trim21/errgo"
	"go.uber.org/zap"

	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/internal/auth"
	"github.com/bangumi/server/internal/collections"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/null"
	"github.com/bangumi/server/internal/subject"
)

type UpdateCollectionRequest struct {
	IP  string
	UID model.UserID

	Comment   null.String
	Tags      []string
	VolStatus null.Uint32
	EpStatus  null.Uint32
	Type      null.Null[collection.SubjectCollection]
	Rate      null.Uint8
	Private   null.Bool
}

type subjectCollectionUpdate struct {
	saved   collection.UserSubjectCollection
	before  collections.SubjectState
	after   collections.SubjectState
	created bool
}

func (ctl Ctrl) UpdateSubjectCollection(
	ctx context.Context,
	u auth.Auth,
	subject model.Subject,
	req UpdateCollectionRequest,
	allowCreate bool,
) (collection.UserSubjectCollection, error) {
	update, err := ctl.buildSubjectUpdate(u, req)
	if err != nil {
		return collection.UserSubjectCollection{}, err
	}

	var result subjectCollectionUpdate
	at := time.Now()
	err = ctl.tx.Transaction(func(tx *query.Query) error {
		var txErr error
		result, txErr = ctl.updateSubjectCollectionTx(
			ctx, ctl.collection.WithQuery(tx), u.ID, subject, at, req.IP, update, allowCreate)
		return txErr
	})
	if err != nil {
		return collection.UserSubjectCollection{}, errgo.Wrap(err, "update subject collection")
	}

	ctl.refreshSubjectCounts(ctx, subject.ID, result.before, result.after, result.created)

	if err := ctl.mayCreateTimeline(ctx, u, req, subject.ID, result.saved); err != nil {
		return collection.UserSubjectCollection{}, err
	}

	return result.saved, nil
}

func (ctl Ctrl) buildSubjectUpdate(u auth.Auth, req UpdateCollectionRequest) (collections.SubjectUpdate, error) {
	update := collections.SubjectUpdate{
		Comment: req.Comment,
		Vols:    req.VolStatus,
		Eps:     req.EpStatus,
		Type:    req.Type,
		Rate:    req.Rate,
		Private: req.Private,
	}
	if req.Tags != nil {
		update.Tags = null.New(req.Tags)
	}

	if req.Comment.Set || req.Tags != nil {
		ban := (req.Comment.Set && ctl.dam.NeedReview(req.Comment.Value)) ||
			(req.Tags != nil && lo.ContainsBy(req.Tags, ctl.dam.NeedReview))
		update.ShadowBan = null.New(ban)
	}
	if u.Permission.BanSubjectInterest {
		update.ShadowBan = null.New(true)
	}

	if err := update.Normalize(); err != nil {
		return collections.SubjectUpdate{}, err
	}

	return update, nil
}

func (ctl Ctrl) updateSubjectCollectionTx(
	ctx context.Context,
	repo collections.Repo,
	userID model.UserID,
	subject model.Subject,
	at time.Time,
	ip string,
	update collections.SubjectUpdate,
	allowCreate bool,
) (subjectCollectionUpdate, error) {
	before, created, err := repo.LockSubjectCollection(ctx, userID, subject, allowCreate)
	if err != nil {
		return subjectCollectionUpdate{}, errgo.Trace(err)
	}

	after := update.Apply(before)

	if update.Tags.Set {
		tags, affected, replaceErr := repo.ReplaceSubjectTags(ctx, userID, subject, at, after.Tags)
		if replaceErr != nil {
			return subjectCollectionUpdate{}, errgo.Trace(replaceErr)
		}
		after.Tags = tags

		if len(affected) != 0 {
			if refreshErr := repo.RefreshSubjectTags(ctx, subject.ID, affected); refreshErr != nil {
				return subjectCollectionUpdate{}, errgo.Trace(refreshErr)
			}
		}
	}

	saved, err := repo.SaveSubjectCollection(ctx, before, after, at, ip, created)
	if err != nil {
		return subjectCollectionUpdate{}, errgo.Trace(err)
	}

	return subjectCollectionUpdate{saved: saved, before: before, after: after, created: created}, nil
}

func (ctl Ctrl) refreshSubjectCounts(
	ctx context.Context, subjectID model.SubjectID, before, after collections.SubjectState, created bool,
) {
	if created || before.Type != after.Type {
		if err := ctl.collection.RefreshSubjectCollectionCount(ctx, subjectID); err != nil {
			ctl.log.Error("failed to update collection counts", zap.Error(err), zap.Uint32("subject_id", subjectID))
		}
	}

	if before.Rate != after.Rate {
		if err := ctl.collection.RefreshSubjectRateCount(ctx, subjectID, before.Rate, after.Rate); err != nil {
			ctl.log.Error("failed to update collection counts", zap.Error(err), zap.Uint32("subject_id", subjectID))
		}
	}
}

func (ctl Ctrl) mayCreateTimeline(
	ctx context.Context,
	u auth.Auth,
	req UpdateCollectionRequest,
	subjectID model.SubjectID,
	collect collection.UserSubjectCollection,
) error {
	if collect.Private {
		return nil
	}

	if req.Type.Set {
		sj, err := ctl.subjectCached.Get(ctx, subjectID, subject.Filter{})
		if err != nil {
			return err
		}

		err = ctl.timeline.ChangeSubjectCollection(ctx,
			u.ID, sj, collect.Type, collect.ID, collect.Comment, collect.Rate)
		if err != nil {
			ctl.log.Error("failed to create associated timeline", zap.Error(err))
			return errgo.Wrap(err, "timelineRepo.Create")
		}
	}

	if req.EpStatus.Set || req.VolStatus.Set {
		sj, err := ctl.subjectCached.Get(ctx, subjectID, subject.Filter{})
		if err != nil {
			return err
		}
		err = ctl.timeline.ChangeSubjectProgress(ctx, u.ID, sj, req.EpStatus.Value, req.VolStatus.Value)
		if err != nil {
			ctl.log.Error("failed to create associated timeline", zap.Error(err))
			return errgo.Wrap(err, "timelineRepo.Create")
		}
	}

	return nil
}
