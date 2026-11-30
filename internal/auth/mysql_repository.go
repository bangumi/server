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

package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/trim21/errgo"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/bangumi/server/dal/query"
	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/gstr"
	"github.com/bangumi/server/internal/user"
)

func NewMysqlRepo(q *query.Query, log *zap.Logger, db *sqlx.DB) Repo {
	return mysqlRepo{
		q:   q,
		log: log.Named("auth.mysqlRepo"),
		db:  db,
	}
}

type mysqlRepo struct {
	q   *query.Query
	db  *sqlx.DB
	log *zap.Logger
}

func (m mysqlRepo) GetByToken(ctx context.Context, token string) (UserInfo, error) {
	var access struct {
		UserID string         `db:"user_id"`
		Scope  sql.NullString `db:"scope"`
	}
	err := m.db.GetContext(ctx, &access,
		`select user_id, scope from chii_oauth_access_tokens
               where access_token = BINARY ? and expires > ? limit 1`, token, time.Now())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserInfo{}, gerr.ErrNotFound
		}

		return UserInfo{}, errgo.Wrap(err, "gorm")
	}

	id, err := gstr.ParseUint32(access.UserID)
	if err != nil || id == 0 {
		m.log.Error("wrong UserID in OAuth Access table", zap.String("user_id", access.UserID))
		return UserInfo{}, errgo.Wrap(err, "parsing user id")
	}

	var u struct {
		Regdate             int64        `db:"regdate"`
		GroupID             user.GroupID `db:"groupid"`
		ACL                 string       `db:"acl"`
		EmailVerified       uint8        `db:"email_verified"`
		EmailVerifyDateline uint32       `db:"email_verify_dateline"`
	}

	err = m.db.GetContext(ctx, &u, `select m.regdate, m.groupid, m.acl,
        coalesce(f.email_verified, 0) as email_verified,
        coalesce(f.email_verify_dateline, 0) as email_verify_dateline
        from chii_members m
        left join chii_memberfields f on f.uid = m.uid
        where m.uid = ? limit 1`, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return UserInfo{}, gerr.ErrNotFound
		}

		return UserInfo{}, errgo.Wrap(err, "gorm")
	}

	permission, err := decodePermission([]byte(u.ACL))
	if err != nil {
		return UserInfo{}, errgo.Wrap(err, "parsing personal permissions")
	}

	scope, legacy := parseTokenScope(access.Scope)

	return UserInfo{
		RegTime:       time.Unix(u.Regdate, 0),
		ID:            id,
		GroupID:       u.GroupID,
		Permission:    permission,
		EmailVerified: isEmailVerified(u.EmailVerified, u.EmailVerifyDateline),
		Scope:         scope,
		Legacy:        legacy,
	}, nil
}

// isEmailVerified follows the legacy rule: an empty verify dateline means the
// account predates email verification and is treated as verified.
func isEmailVerified(verified uint8, dateline uint32) bool {
	return verified != 0 || dateline == 0
}

func parseTokenScope(scope sql.NullString) (Scope, bool) {
	if !scope.Valid || scope.String == "" {
		return nil, true
	}

	var parsed map[string]bool
	if err := json.Unmarshal([]byte(scope.String), &parsed); err != nil {
		return Scope{}, false
	}

	return parsed, false
}

func (m mysqlRepo) GetTokensByUser(ctx context.Context, userID model.UserID) ([]string, error) {
	var tokens []string
	err := m.db.SelectContext(ctx, &tokens,
		`select access_token from chii_oauth_access_tokens where user_id = ? and expires > ?`,
		strconv.FormatUint(uint64(userID), 10), time.Now())
	if err != nil {
		return nil, errgo.Wrap(err, "gorm")
	}

	return tokens, nil
}

func (m mysqlRepo) GetPermission(ctx context.Context, groupID uint8) (Permission, error) {
	r, err := m.q.UserGroup.WithContext(ctx).Where(m.q.UserGroup.ID.Eq(groupID)).Take()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			m.log.Error("can't find permission for group", zap.Uint8("user_group_id", groupID))
			return Permission{}, nil
		}
		return Permission{}, errgo.Wrap(err, "dal")
	}

	p, err := parseSerializedPermission(r.Perm)
	if err != nil {
		m.log.Error("failed to decode php serialized content", zap.Error(err), zap.Uint8("user_group_id", groupID))
		return Permission{}, nil
	}

	return p, nil
}
