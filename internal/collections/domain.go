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

package collections

import (
	"context"
	"time"

	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/model"
)

type Repo interface { //nolint:interfacebloat
	// WithQuery is used to replace repo's query to txn
	WithQuery(query *query.Query) Repo
	CountSubjectCollections(
		ctx context.Context,
		userID model.UserID,
		subjectType model.SubjectType,
		collectionType collection.SubjectCollection,
		showPrivate bool,
	) (int64, error)

	ListSubjectCollection(
		ctx context.Context,
		userID model.UserID,
		subjectType model.SubjectType,
		collectionType collection.SubjectCollection,
		showPrivate bool,
		limit, offset int,
	) ([]collection.UserSubjectCollection, error)

	GetSubjectCollection(
		ctx context.Context, userID model.UserID, subjectID model.SubjectID,
	) (collection.UserSubjectCollection, error)

	GetSubjectEpisodesCollection(
		ctx context.Context, userID model.UserID, subjectID model.SubjectID,
	) (collection.UserSubjectEpisodesCollection, error)

	LockSubjectCollection(
		ctx context.Context, userID model.UserID, subject model.Subject, allowCreate bool,
	) (SubjectState, bool, error)

	SaveSubjectCollection(
		ctx context.Context, before, after SubjectState,
		at time.Time, ip string, created bool,
	) (collection.UserSubjectCollection, error)

	ReplaceSubjectTags(
		ctx context.Context, userID model.UserID, subject model.Subject,
		at time.Time, tags []string,
	) ([]string, []uint32, error)

	RefreshSubjectTags(ctx context.Context, subjectID model.SubjectID, affected []uint32) error

	RefreshSubjectCollectionCount(ctx context.Context, subjectID model.SubjectID) error

	RefreshSubjectRateCount(ctx context.Context, subjectID model.SubjectID, before, after uint8) error

	UpdateEpisodeCollection(
		ctx context.Context,
		userID model.UserID, subjectID model.SubjectID,
		episodeIDs []model.EpisodeID, collection collection.EpisodeCollection,
		at time.Time,
	) (collection.UserSubjectEpisodesCollection, error)

	GetPersonCollection(
		ctx context.Context, userID model.UserID,
		cat collection.PersonCollectCategory, targetID model.PersonID,
	) (collection.UserPersonCollection, error)

	AddPersonCollection(
		ctx context.Context, userID model.UserID,
		cat collection.PersonCollectCategory, targetID model.PersonID,
	) error

	RemovePersonCollection(
		ctx context.Context, userID model.UserID,
		cat collection.PersonCollectCategory, targetID model.PersonID,
	) error

	CountPersonCollections(
		ctx context.Context,
		userID model.UserID,
		cat collection.PersonCollectCategory,
	) (int64, error)

	ListPersonCollection(
		ctx context.Context,
		userID model.UserID,
		cat collection.PersonCollectCategory,
		limit, offset int,
	) ([]collection.UserPersonCollection, error)
}
