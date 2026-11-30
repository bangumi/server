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

	"github.com/trim21/errgo"
	"go.uber.org/zap"

	"github.com/bangumi/server/internal/pkg/logger/log"
)

// OnMemberFieldChange revokes the user's cached authorization after the email
// verification state changes, so it takes effect without waiting for the token cache to expire.
func (e *eventHandler) OnMemberFieldChange(ctx context.Context, key json.RawMessage, payload Payload) error {
	if payload.Op != opUpdate {
		return nil
	}

	var k UserKey
	if err := json.Unmarshal(key, &k); err != nil {
		e.log.Error("failed to unmarshal json", zap.Error(err))
		return errgo.Wrap(err, "json.Unmarshal")
	}

	var before memberFieldPayload
	if err := json.Unmarshal(payload.Before, &before); err != nil {
		return errgo.Wrap(err, "json")
	}
	var after memberFieldPayload
	if err := json.Unmarshal(payload.After, &after); err != nil {
		return errgo.Wrap(err, "json")
	}

	if before.EmailVerified == after.EmailVerified && before.EmailVerifyDateline == after.EmailVerifyDateline {
		return nil
	}

	if err := e.auth.RevokeUserTokens(ctx, k.ID); err != nil {
		e.log.Error("failed to revoke user tokens", log.User(k.ID), zap.Error(err))
		return errgo.Wrap(err, "auth.RevokeUserTokens")
	}

	return nil
}

type memberFieldPayload struct {
	EmailVerified       uint8  `json:"email_verified"`
	EmailVerifyDateline uint32 `json:"email_verify_dateline"`
}
