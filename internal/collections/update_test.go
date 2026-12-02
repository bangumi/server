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

package collections_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/collections"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/pkg/null"
)

func TestSubjectUpdateNormalize_Comment(t *testing.T) {
	t.Parallel()

	u := collections.SubjectUpdate{Comment: null.New("  comment  ")}
	require.NoError(t, u.Normalize())
	require.Equal(t, "comment", u.Comment.Value)
	require.True(t, u.Comment.Set)

	u = collections.SubjectUpdate{Comment: null.New("   ")}
	require.NoError(t, u.Normalize())
	require.Empty(t, u.Comment.Value)

	u = collections.SubjectUpdate{Comment: null.New("bad\x00comment")}
	require.ErrorIs(t, u.Normalize(), gerr.ErrInvisibleChar)
}

func TestSubjectUpdateNormalize_Tags(t *testing.T) {
	t.Parallel()

	u := collections.SubjectUpdate{Tags: null.New([]string{"  tag  ", "tag", "Ａ"})}
	require.NoError(t, u.Normalize())
	require.Equal(t, []string{"tag", "A"}, u.Tags.Value)

	u = collections.SubjectUpdate{Tags: null.New([]string{})}
	require.NoError(t, u.Normalize())
	require.Empty(t, u.Tags.Value)
	require.True(t, u.Tags.Set)

	u = collections.SubjectUpdate{}
	require.NoError(t, u.Normalize())
	require.False(t, u.Tags.Set)

	u = collections.SubjectUpdate{Tags: null.New([]string{"bad\x00tag"})}
	require.ErrorIs(t, u.Normalize(), gerr.ErrInvisibleChar)
}

func TestSubjectUpdateNormalize_Validate(t *testing.T) {
	t.Parallel()

	u := collections.SubjectUpdate{Rate: null.New(uint8(11))}
	require.ErrorIs(t, u.Normalize(), gerr.ErrInput)

	u = collections.SubjectUpdate{Type: null.New(collection.SubjectCollectionAll)}
	require.ErrorIs(t, u.Normalize(), gerr.ErrInput)

	u = collections.SubjectUpdate{Type: null.New(collection.SubjectCollectionWish)}
	require.NoError(t, u.Normalize())
}

func TestSubjectUpdateApply_ClearsRateWhenSwitchingToWish(t *testing.T) {
	t.Parallel()

	before := collections.SubjectState{Type: collection.SubjectCollectionDoing, Rate: 8}
	u := collections.SubjectUpdate{Type: null.New(collection.SubjectCollectionWish)}

	after := u.Apply(before)
	require.Equal(t, collection.SubjectCollectionWish, after.Type)
	require.Zero(t, after.Rate)
}
