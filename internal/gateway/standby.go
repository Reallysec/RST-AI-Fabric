// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"net/http"
	"strings"
)

// WriteStandby answers a /v1 request that reached a gateway which is not the
// active one of its pair, in the client's error format.
func WriteStandby(w http.ResponseWriter, r *http.Request) {
	writeError(w, strings.HasPrefix(r.URL.Path, "/v1/messages"), http.StatusServiceUnavailable, "server_error", "gateway_standby",
		"this gateway is on standby; send requests to the active gateway or the load balancer address")
}
