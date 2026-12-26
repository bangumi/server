// SPDX-License-Identifier: AGPL-3.0-only

package req_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"github.com/bangumi/server/web/req"
	"github.com/bangumi/server/web/res"
)

func TestGetPageQuery(t *testing.T) {
	t.Parallel()

	const offsetTooLarge = "offset should be less than or equal to 1000"
	for _, tc := range []struct {
		name   string
		parse  func(*echo.Context) (req.PageQuery, error)
		query  string
		limit  int
		offset int
		errMsg string
	}{
		{"default", req.GetPageQuery, "", 30, 0, ""},
		{"episode default", req.GetEpisodePageQuery, "", 100, 0, ""},
		{"browse default", req.GetBrowsePageQuery, "", 30, 0, ""},
		{"search default", req.GetSearchPageQuery, "", 10, 0, ""},

		{"deep page", req.GetPageQuery, "limit=100&offset=1001", 100, 1001, ""},
		{"deep episode page", req.GetEpisodePageQuery, "limit=1000&offset=50000", 1000, 50000, ""},
		{"browse boundary", req.GetBrowsePageQuery, "limit=100&offset=1000", 100, 1000, ""},
		{"search clamps limit", req.GetSearchPageQuery, "limit=21&offset=1000", 20, 1000, ""},
		{"browse offset", req.GetBrowsePageQuery, "offset=1001", 0, 0, offsetTooLarge},
		{"search offset", req.GetSearchPageQuery, "offset=1001", 0, 0, offsetTooLarge},

		{"limit", req.GetPageQuery, "limit=101", 0, 0, "limit should less equal than 100"},
		{"episode limit", req.GetEpisodePageQuery, "limit=1001", 0, 0, "limit should less equal than 1000"},
		{"browse limit first", req.GetBrowsePageQuery, "limit=101&offset=1001", 0, 0, "limit should less equal than 100"},
		{"invalid limit", req.GetPageQuery, "limit=x", 0, 0, `can't parse query args limit as int: "x"`},
		{"zero limit", req.GetSearchPageQuery, "limit=0", 0, 0, "limit should be greater than zero"},
		{"invalid offset", req.GetSearchPageQuery, "offset=x", 0, 0, `can't parse query args offset as int: "x"`},
		{"negative offset", req.GetPageQuery, "offset=-1", 0, 0, "offset should be greater than or equal to 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?"+tc.query, nil)
			got, err := tc.parse(echo.New().NewContext(r, httptest.NewRecorder()))
			if tc.errMsg != "" {
				require.ErrorIs(t, err, res.BadRequest(tc.errMsg))
				return
			}
			require.NoError(t, err)
			require.Equal(t, req.PageQuery{Limit: tc.limit, Offset: tc.offset}, got)
		})
	}
}
