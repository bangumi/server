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

package auth_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/auth"
	"github.com/bangumi/server/internal/cachekey"
	"github.com/bangumi/server/internal/mocks"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/cache"
	"github.com/bangumi/server/internal/pkg/test"
	"github.com/bangumi/server/internal/user"
)

func TestService_GetByToken(t *testing.T) {
	t.Parallel()

	var m = mocks.NewAuthRepo(t)
	m.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
		Return(auth.UserInfo{
			GroupID: 2, Permission: auth.PersonalPermission{EpEdit: lo.ToPtr(true), BanPost: lo.ToPtr(false)},
			EmailVerified: true,
		}, nil)
	m.EXPECT().GetPermission(mock.Anything, user.GroupID(2)).
		Return(auth.Permission{EpEdit: true, BanPost: true, Report: true}, nil)

	s := auth.NewService(m, mocks.NewUserRepo(t), zap.NewNop(), cache.NewNoop())

	a, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.NoError(t, err)

	require.Equal(t, user.GroupID(2), a.GroupID)
	require.Equal(t, auth.Permission{EpEdit: true, Report: true}, a.Permission)
}

func TestService_GetByTokenBanned(t *testing.T) {
	t.Parallel()

	t.Run("group permission", func(t *testing.T) {
		t.Parallel()

		repo := mocks.NewAuthRepo(t)
		repo.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
			Return(auth.UserInfo{GroupID: 10}, nil)
		repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).
			Return(auth.Permission{BanVisit: true}, nil)

		s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cache.NewNoop())

		_, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
		require.ErrorIs(t, err, gerr.ErrBanned)
	})

	t.Run("personal permission", func(t *testing.T) {
		t.Parallel()

		repo := mocks.NewAuthRepo(t)
		repo.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
			Return(auth.UserInfo{
				GroupID: 10, Permission: auth.PersonalPermission{Deleted: lo.ToPtr(true)},
			}, nil)
		repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).Return(auth.Permission{}, nil)

		s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cache.NewNoop())

		_, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
		require.ErrorIs(t, err, gerr.ErrBanned)
	})
}

func TestService_GetByTokenEmailNotVerified(t *testing.T) {
	t.Parallel()

	repo := mocks.NewAuthRepo(t)
	repo.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
		Return(auth.UserInfo{GroupID: 10}, nil)
	repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).Return(auth.Permission{}, nil)

	s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cache.NewNoop())

	_, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.ErrorIs(t, err, gerr.ErrEmailNotVerified)
}

func TestService_ReusesAuthCacheWithPersonalACL(t *testing.T) {
	t.Parallel()

	repo := mocks.NewAuthRepo(t)
	repo.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
		Return(auth.UserInfo{
			GroupID: 10, Permission: auth.PersonalPermission{BanPost: lo.ToPtr(true)}, EmailVerified: true,
		}, nil).Once()
	repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).Return(auth.Permission{}, nil).Once()

	cached := &authCacheStub{RedisCache: cache.NewNoop()}
	s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cached)
	for range 2 {
		result, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
		require.NoError(t, err)
		require.True(t, result.Permission.BanPost)
	}
	require.Equal(t, 10*time.Minute, cached.ttl)
}

func TestService_ReloadsLegacyCacheWithoutReplacingIt(t *testing.T) {
	t.Parallel()

	repo := mocks.NewAuthRepo(t)
	repo.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
		Return(auth.UserInfo{
			GroupID: 10, Permission: auth.PersonalPermission{BanPost: lo.ToPtr(true)}, EmailVerified: true,
		}, nil).Once()
	repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).Return(auth.Permission{}, nil).Once()

	cached := &authCacheStub{
		RedisCache: cache.NewNoop(),
		data:       []byte(`{"GroupID":10,"Permission":{}}`),
	}
	s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cached)

	result, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.NoError(t, err)
	require.True(t, result.Permission.BanPost)
	require.Zero(t, cached.ttl)
}

func TestService_CachedEmptyACLDoesNotTriggerReload(t *testing.T) {
	t.Parallel()

	repo := mocks.NewAuthRepo(t)
	repo.EXPECT().GetPermission(mock.Anything, user.GroupID(10)).
		Return(auth.Permission{BanPost: true}, nil).Once()
	cached := &authCacheStub{
		RedisCache: cache.NewNoop(),
		data:       []byte(`{"GroupID":10,"Permission":{},"EmailVerified":true,"version":2}`),
	}
	s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), cached)

	result, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.NoError(t, err)
	require.True(t, result.Permission.BanPost)
	require.Zero(t, cached.ttl)
}

type authCacheStub struct {
	cache.RedisCache
	data []byte
	ttl  time.Duration
}

func (c *authCacheStub) Get(_ context.Context, _ string, value any) (bool, error) {
	if c.data == nil {
		return false, nil
	}
	return true, json.Unmarshal(c.data, value)
}

func (c *authCacheStub) SetNX(_ context.Context, _ string, value any, ttl time.Duration) (bool, error) {
	if c.data != nil {
		return false, nil
	}
	c.ttl = ttl
	var err error
	c.data, err = json.Marshal(value)
	return err == nil, err
}

func TestService_GetByTokenCacheMissUsesSetNX(t *testing.T) {
	t.Parallel()

	var c = mocks.NewRedisCache(t)
	c.EXPECT().Get(mock.Anything, cachekey.AuthToken(test.TreeHoleAccessToken), mock.Anything).
		Return(false, nil)
	c.EXPECT().SetNX(mock.Anything, cachekey.AuthToken(test.TreeHoleAccessToken), mock.Anything, 10*time.Minute).
		Return(true, nil)

	var m = mocks.NewAuthRepo(t)
	m.EXPECT().GetByToken(mock.Anything, test.TreeHoleAccessToken).
		Return(auth.UserInfo{GroupID: 2, EmailVerified: true}, nil)
	m.EXPECT().GetPermission(mock.Anything, user.GroupID(2)).Return(auth.Permission{}, nil)

	s := auth.NewService(m, mocks.NewUserRepo(t), zap.NewNop(), c)

	_, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.NoError(t, err)
}

func TestService_GetByTokenRevoked(t *testing.T) {
	t.Parallel()

	var c = mocks.NewRedisCache(t)
	c.EXPECT().Get(mock.Anything, cachekey.AuthToken(test.TreeHoleAccessToken), mock.Anything).
		RunAndReturn(func(_ context.Context, _ string, value any) (bool, error) {
			return true, json.Unmarshal([]byte(`{"revoked":true}`), value)
		})

	s := auth.NewService(mocks.NewAuthRepo(t), mocks.NewUserRepo(t), zap.NewNop(), c)

	_, err := s.GetByToken(context.Background(), test.TreeHoleAccessToken)
	require.ErrorIs(t, err, gerr.ErrNotFound)
}

func TestService_RevokeToken(t *testing.T) {
	t.Parallel()

	var cached []byte

	var c = mocks.NewRedisCache(t)
	c.EXPECT().Set(mock.Anything, cachekey.AuthToken(test.TreeHoleAccessToken), mock.Anything, 10*time.Minute).
		Run(func(_ context.Context, _ string, value any, _ time.Duration) {
			cached, _ = json.Marshal(value)
		}).
		Return(nil)

	s := auth.NewService(mocks.NewAuthRepo(t), mocks.NewUserRepo(t), zap.NewNop(), c)

	require.NoError(t, s.RevokeToken(context.Background(), test.TreeHoleAccessToken))

	var entry map[string]any
	require.NoError(t, json.Unmarshal(cached, &entry))
	require.Equal(t, true, entry["revoked"])
}

func TestService_RevokeUserTokens(t *testing.T) {
	t.Parallel()

	const (
		userID = model.UserID(1)
		token1 = "token-1"
		token2 = "token-2"
	)

	repo := mocks.NewAuthRepo(t)
	repo.EXPECT().GetTokensByUser(mock.Anything, userID).Return([]string{token1, token2}, nil)

	c := mocks.NewRedisCache(t)
	c.EXPECT().Set(mock.Anything, cachekey.AuthToken(token1), mock.Anything, 10*time.Minute).Return(nil)
	c.EXPECT().Set(mock.Anything, cachekey.AuthToken(token2), mock.Anything, 10*time.Minute).Return(nil)

	s := auth.NewService(repo, mocks.NewUserRepo(t), zap.NewNop(), c)
	require.NoError(t, s.RevokeUserTokens(context.Background(), userID))
}
