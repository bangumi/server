// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTokenScope_LegacyNull(t *testing.T) {
	t.Parallel()

	scope, legacy := parseTokenScope(sql.NullString{})
	require.True(t, legacy)
	require.Nil(t, scope)
}

func TestParseTokenScope_LegacyEmptyString(t *testing.T) {
	t.Parallel()

	scope, legacy := parseTokenScope(sql.NullString{Valid: true, String: ""})
	require.True(t, legacy)
	require.Nil(t, scope)
}

func TestParseTokenScope_Object(t *testing.T) {
	t.Parallel()

	scope, legacy := parseTokenScope(sql.NullString{
		Valid:  true,
		String: `{"write:collection":true,"write:indices":false}`,
	})
	require.False(t, legacy)
	require.Equal(t, Scope{"write:collection": true, "write:indices": false}, scope)
}

func TestParseTokenScope_NonObject(t *testing.T) {
	t.Parallel()

	scope, legacy := parseTokenScope(sql.NullString{Valid: true, String: `["write:collection"]`})
	require.False(t, legacy)
	require.Empty(t, scope)
}

func TestIsEmailVerified(t *testing.T) {
	t.Parallel()

	require.True(t, isEmailVerified(1, 0), "verified account")
	require.True(t, isEmailVerified(1, 1700000000), "verified account with verify dateline")
	require.True(t, isEmailVerified(0, 0), "account predates email verification")
	require.False(t, isEmailVerified(0, 1700000000), "requested but never verified")
	require.True(t, isEmailVerified(2, 1700000000), "email change in progress keeps the account verified")
}
