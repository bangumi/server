// SPDX-License-Identifier: AGPL-3.0-only
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>

package util_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"github.com/bangumi/server/config/env"
	"github.com/bangumi/server/web/util"
)

func TestDetailForInternalError(t *testing.T) {
	t.Parallel()

	old := env.Production
	t.Cleanup(func() { env.Production = old })

	e := echo.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v0/foo?x=1", nil)
	c := e.NewContext(req, httptest.NewRecorder())
	err := errors.New("secret database error")

	env.Production = true
	d := util.DetailForInternalError(c, err)
	require.Empty(t, d.Error)
	require.Equal(t, "/v0/foo", d.Path)
	require.Equal(t, http.MethodGet, d.Method)
	require.Equal(t, "x=1", d.QueryString)

	env.Production = false
	d = util.DetailForInternalError(c, err)
	require.Equal(t, "secret database error", d.Error)
}
