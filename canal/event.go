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
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/redis/rueidis"
	"github.com/trim21/errgo"
	"go.uber.org/zap"

	"github.com/bangumi/server/config"
	"github.com/bangumi/server/internal/auth"
	"github.com/bangumi/server/internal/model"
	"github.com/bangumi/server/internal/pkg/logger/log"
	"github.com/bangumi/server/internal/search"
	"github.com/bangumi/server/internal/tag"
	"github.com/bangumi/server/web/session"
)

func newEventHandler(
	log *zap.Logger,
	appConfig config.AppConfig,
	session session.Manager,
	authService auth.Service,
	redis rueidis.Client,
	stream Stream,
	tag tag.Repo,
	search search.Client,
	s3 *s3.Client,
) *eventHandler {
	return &eventHandler{
		redis:   redis,
		config:  appConfig,
		session: session,
		auth:    authService,
		search:  search,
		s3:      s3,
		stream:  stream,
		log:     log.Named("eventHandler"),
		tag:     tag,
	}
}

type eventHandler struct {
	closed  atomic.Bool
	config  config.AppConfig
	session session.Manager
	auth    auth.Service
	log     *zap.Logger
	search  search.Client
	stream  Stream
	s3      *s3.Client // optional, check nil before use
	redis   rueidis.Client
	tag     tag.Repo
}

func (e *eventHandler) start() error {
	ee := e.stream.Read(context.Background(), func(msg Msg) error {
		e.log.Debug("new message", zap.String("topic", msg.Topic), zap.String("id", msg.ID))

		err := e.onMessage(msg.Key, msg.Value)
		if err != nil {
			e.log.Error("failed to handle stream msg",
				zap.Error(err), zap.String("stream", msg.Topic), zap.String("id", msg.ID))
			return errgo.Trace(err)
		}

		return nil
	})

	return errgo.Trace(ee)
}

func (e *eventHandler) Close() error {
	e.closed.Store(true)
	e.search.Close()
	return nil
}

func (e *eventHandler) OnUserPasswordChange(ctx context.Context, id model.UserID) error {
	if err := e.session.RevokeUser(ctx, id); err != nil {
		e.log.Error("failed to revoke user", log.User(id), zap.Error(err))
		return errgo.Wrap(err, "session.RevokeUser")
	}

	return nil
}

func (e *eventHandler) onMessage(key, value []byte) error {
	if len(value) == 0 {
		// fake event, just ignore
		// https://debezium.io/documentation/reference/stable/connectors/mysql.html#mysql-tombstone-events
		return nil
	}

	var p Payload
	if err := json.Unmarshal(value, &p); err != nil {
		e.log.Warn("failed to parse kafka value", zap.String("table", p.Source.Table), zap.Error(err))
		return nil
	}

	e.log.Debug("new message", zap.String("table", p.Source.Table))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var err error
	switch p.Source.Table {
	case "chii_subject_fields":
		err = e.OnSubjectField(ctx, key, p)
	case "chii_subjects":
		err = e.OnSubject(ctx, key, p)
	case "chii_characters":
		err = e.OnCharacter(ctx, key, p)
	case "chii_persons":
		err = e.OnPerson(ctx, key, p)
	case "chii_members":
		err = e.OnUserChange(ctx, key, p)
	case "chii_memberfields":
		err = e.OnMemberFieldChange(ctx, key, p)
	case "chii_oauth_access_tokens":
		err = e.OnAccessToken(ctx, p)
	}

	return err
}

const (
	opCreate   = "c"
	opDelete   = "d"
	opUpdate   = "u"
	opSnapshot = "r" // just ignore them, production debezium disable snapshot.
)

// https://debezium.io/documentation/reference/connectors/mysql.html
// Table 9. Overview of change event basic content

type Payload struct {
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
	Source source          `json:"source"`
	Op     string          `json:"op"`
}

type source struct {
	Table string `json:"table"`
}
