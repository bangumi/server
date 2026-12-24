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

package req

import (
	"strconv"

	"github.com/labstack/echo/v5"

	"github.com/bangumi/server/web/res"
)

const (
	defaultPageLimit    = 30
	maxPageLimit        = 100
	episodeDefaultLimit = 100
	episodeMaxLimit     = 1000
	searchDefaultLimit  = 10
	searchMaxLimit      = 20
	maxPageOffset       = 1000
)

type PageQuery struct {
	Limit  int
	Offset int
}

func (q PageQuery) Check(count int64) error {
	if q.Offset > int(count) {
		return res.BadRequest("offset should be less than or equal to " + strconv.FormatInt(count, 10))
	}

	return nil
}

func GetPageQuery(c *echo.Context) (PageQuery, error) {
	return parsePageQuery(c, defaultPageLimit, maxPageLimit, false /* softLimit */)
}

func GetEpisodePageQuery(c *echo.Context) (PageQuery, error) {
	return parsePageQuery(c, episodeDefaultLimit, episodeMaxLimit, false /* softLimit */)
}

func GetBrowsePageQuery(c *echo.Context) (PageQuery, error) {
	q, err := GetPageQuery(c)
	if err != nil {
		return q, err
	}
	return q, q.Check(maxPageOffset)
}

func GetSearchPageQuery(c *echo.Context) (PageQuery, error) {
	q, err := parsePageQuery(c, searchDefaultLimit, searchMaxLimit, true /* softLimit */)
	if err != nil {
		return q, err
	}
	return q, q.Check(maxPageOffset)
}

func parsePageQuery(c *echo.Context, defaultLimit, maxLimit int, softLimit bool) (PageQuery, error) {
	q := PageQuery{Limit: defaultLimit}
	var err error

	raw := c.QueryParam("limit")
	if raw != "" {
		q.Limit, err = strconv.Atoi(raw)
		if err != nil {
			return q, res.BadRequest("can't parse query args limit as int: " + strconv.Quote(raw))
		}

		if !softLimit && q.Limit > maxLimit {
			return q, res.BadRequest("limit should less equal than " + strconv.Itoa(maxLimit))
		}
		if q.Limit <= 0 {
			return q, res.BadRequest("limit should be greater than zero")
		}
		if softLimit {
			q.Limit = min(q.Limit, maxLimit)
		}
	}

	raw = c.QueryParam("offset")
	if raw != "" {
		q.Offset, err = strconv.Atoi(raw)
		if err != nil {
			return q, res.BadRequest("can't parse query args offset as int: " + strconv.Quote(raw))
		}

		if q.Offset < 0 {
			return q, res.BadRequest("offset should be greater than or equal to 0")
		}
	}

	return q, nil
}
