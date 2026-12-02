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

package collections

import (
	"strings"

	"github.com/samber/lo"
	"github.com/trim21/errgo"
	"golang.org/x/text/unicode/norm"

	"github.com/bangumi/server/domain/gerr"
	"github.com/bangumi/server/internal/collections/domain/collection"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/dam"
	"github.com/bangumi/server/internal/pkg/generic/slice"
	"github.com/bangumi/server/internal/pkg/null"
)

// SubjectState 是收藏行在事务内的可变字段快照。
type SubjectState struct {
	ID          uint64
	SubjectID   model.SubjectID
	SubjectType uint8
	Type        collection.SubjectCollection
	Rate        uint8
	Privacy     collection.CollectPrivacy
	Comment     string
	HasComment  bool
	Tags        []string
	VolStatus   uint32
	EpStatus    uint32
}

// SubjectUpdate 只包含调用方显式提供的字段。
type SubjectUpdate struct {
	Comment   null.String
	Tags      null.Null[[]string]
	Vols      null.Uint32
	Eps       null.Uint32
	Type      null.Null[collection.SubjectCollection]
	Rate      null.Uint8
	Private   null.Bool
	ShadowBan null.Bool
}

// Normalize 校验并归一化本次提供的字段，不修改未提供的字段。
func (u *SubjectUpdate) Normalize() error {
	if u.Comment.Set {
		comment := strings.TrimSpace(u.Comment.Value)
		if comment != "" {
			if !dam.AllPrintableChar(comment) {
				return errgo.Trace(gerr.ErrInvisibleChar)
			}
			comment = norm.NFC.String(comment)
		}
		u.Comment.Value = comment
	}

	if u.Tags.Set {
		tags := slice.Map(u.Tags.Value, strings.TrimSpace)
		if lo.ContainsBy(tags, func(item string) bool { return !dam.AllPrintableChar(item) }) {
			return errgo.Trace(gerr.ErrInvisibleChar)
		}
		for i, tag := range tags {
			tags[i] = norm.NFKC.String(tag)
		}
		// tag_name 会被旧站模板原样输出，必须与 dam.ValidateTag 的过滤规则保持一致
		tags = lo.Filter(tags, func(item string, _ int) bool { return dam.ValidateTag(item) })
		if len(tags) == 0 {
			u.Tags.Value = nil
		} else {
			u.Tags.Value = lo.Uniq(tags)
		}
	}

	if u.Rate.Set && u.Rate.Value > 10 {
		return errgo.Wrap(gerr.ErrInput, "rate overflow")
	}

	if u.Type.Set && !u.Type.Value.IsValid() {
		return errgo.Wrap(gerr.ErrInput, "invalid collection type")
	}

	return nil
}

// Apply 返回应用本次更新后的收藏状态，不修改未提供的字段。
func (u SubjectUpdate) Apply(cur SubjectState) SubjectState {
	next := cur

	if u.Comment.Set {
		next.Comment = u.Comment.Value
		next.HasComment = u.Comment.Value != ""
	}

	if u.Tags.Set {
		next.Tags = u.Tags.Value
	}

	if u.Vols.Set {
		next.VolStatus = u.Vols.Value
	}

	if u.Eps.Set {
		next.EpStatus = u.Eps.Value
	}

	if u.Type.Set {
		next.Type = u.Type.Value
	}

	if next.Type == collection.SubjectCollectionWish {
		next.Rate = 0
	} else if u.Rate.Set {
		next.Rate = u.Rate.Value
	}

	if u.ShadowBan.Set {
		if u.ShadowBan.Value {
			next.Privacy = collection.CollectPrivacyBan
		} else if next.Privacy == collection.CollectPrivacyBan {
			next.Privacy = collection.CollectPrivacySelf
		}
	}

	if u.Private.Set {
		if next.Privacy != collection.CollectPrivacyBan {
			if u.Private.Value {
				next.Privacy = collection.CollectPrivacySelf
			} else {
				next.Privacy = collection.CollectPrivacyNone
			}
		}
	}

	return next
}
