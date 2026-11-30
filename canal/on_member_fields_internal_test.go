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

package canal

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/bangumi/server/internal/mocks"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/logger"
)

func TestOnMemberFieldChangeRevokesTokensOnEmailVerificationChange(t *testing.T) {
	t.Parallel()

	const userID = model.UserID(1)

	for _, testCase := range []struct {
		name   string
		before string
		after  string
	}{
		{
			name:   "verified",
			before: `{"email_verified":0,"email_verify_dateline":1700000000}`,
			after:  `{"email_verified":1,"email_verify_dateline":1700000000}`,
		},
		{
			name:   "request verify",
			before: `{"email_verified":0,"email_verify_dateline":0}`,
			after:  `{"email_verified":0,"email_verify_dateline":1700000000}`,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			a := mocks.NewAuthService(t)
			a.EXPECT().RevokeUserTokens(mock.Anything, userID).Return(nil)

			e := eventHandler{auth: a, log: logger.Copy()}
			err := e.OnMemberFieldChange(context.Background(), json.RawMessage(`{"uid":1}`), Payload{
				Op:     opUpdate,
				Before: json.RawMessage(testCase.before),
				After:  json.RawMessage(testCase.after),
			})
			require.NoError(t, err)
		})
	}
}

func TestOnMemberFieldChangeIgnoresUnrelatedUpdate(t *testing.T) {
	t.Parallel()

	e := eventHandler{auth: mocks.NewAuthService(t), log: logger.Copy()}
	err := e.OnMemberFieldChange(context.Background(), json.RawMessage(`{"uid":1}`), Payload{
		Op:     opUpdate,
		Before: json.RawMessage(`{"email_verified":0,"email_verify_dateline":0,"bio":"a"}`),
		After:  json.RawMessage(`{"email_verified":0,"email_verify_dateline":0,"bio":"b"}`),
	})
	require.NoError(t, err)
}

func TestOnMemberFieldChangeReturnsTokenRevokeError(t *testing.T) {
	t.Parallel()

	a := mocks.NewAuthService(t)
	a.EXPECT().RevokeUserTokens(mock.Anything, model.UserID(1)).
		Return(errors.New("redis unavailable"))

	e := eventHandler{auth: a, log: logger.Copy()}
	err := e.OnMemberFieldChange(context.Background(), json.RawMessage(`{"uid":1}`), Payload{
		Op:     opUpdate,
		Before: json.RawMessage(`{"email_verified":0,"email_verify_dateline":1700000000}`),
		After:  json.RawMessage(`{"email_verified":1,"email_verify_dateline":1700000000}`),
	})
	require.Error(t, err)
}
