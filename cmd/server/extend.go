// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"context"
	"net/http"

	"github.com/reallysec/rst-ai-fabric/internal/api"
	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// What the enterprise edition replaces or adds (ee.go, from init). The values
// here are the community edition's.
var (
	subcommands = map[string]func(args []string){}
	// openLicense runs once the database is migrated; otherHosts is set when an
	// active/standby pair shares it.
	openLicense = func(ctx context.Context, st *store.Store, otherHosts bool) (edition.License, error) {
		return edition.Community{}, nil
	}
	// startPair listens as a standby and returns once this gateway is the active
	// one of its pair (nil = no active/standby). Nothing but the election may
	// touch the database before that. ctx ending first is returned as its error.
	startPair  func(ctx context.Context, databaseURL string, srv *http.Server) (pair, error)
	extensions []extension
)

type extension struct {
	// gateway adds to the gateway before anything runs (may be nil).
	gateway func(*gateway.Gateway, *store.Store, edition.License)
	run     func(context.Context) // background work until the context ends, after register (may be nil)
	// register adds routes and settings to the console API; it may read the database.
	register func(context.Context, *api.Server, *http.ServeMux) error
}
