/*******************************************************************************
 * Copyright 2026 IOTech Ltd
 *
 * Licensed under the Apache License, Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License. You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software distributed under the License
 * is distributed on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express
 * or implied. See the License for the specific language governing permissions and limitations under
 * the License.
 *******************************************************************************/

package spiffetokenprovider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	bootstrapConfig "github.com/edgexfoundry/go-mod-bootstrap/v4/config"
	"github.com/edgexfoundry/go-mod-core-contracts/v4/clients/logger"
	"github.com/edgexfoundry/go-mod-secrets/v4/pkg/types"
	"github.com/edgexfoundry/go-mod-secrets/v4/secrets"
	"github.com/stretchr/testify/require"
)

func TestSeedKnownSecretsStopsTokenRenewal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/lookup-self"):
			// renewable periodic token, so the client starts its renewal goroutine
			_, _ = w.Write([]byte(`{"data":{"renewable":true,"period":3600,"ttl":3600}}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":{"username":"u","password":"p"}}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	ssConfig := &bootstrapConfig.SecretStoreInfo{
		Type: secrets.DefaultSecretStore, Protocol: u.Scheme, Host: u.Hostname(), Port: port,
		Authentication: types.AuthenticationInfo{AuthType: "X-Vault-Token"},
	}

	// an uncancelled client must be counted, or the zero-count check below proves nothing
	ctx, cancel := context.WithCancel(context.Background())
	_, err = secrets.NewSecretsClient(ctx, types.SecretConfig{
		Type: ssConfig.Type, Protocol: ssConfig.Protocol, Host: ssConfig.Host, Port: ssConfig.Port,
		Authentication: types.AuthenticationInfo{AuthType: "X-Vault-Token", AuthToken: "token"},
	}, logger.NewMockClient(), nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return renewalGoroutines() == 1 }, 2*time.Second, 50*time.Millisecond)
	cancel()
	require.Eventually(t, func() bool { return renewalGoroutines() == 0 }, 2*time.Second, 50*time.Millisecond)

	for i := 0; i < 5; i++ {
		err = NewBootstrap().seedKnownSecrets(context.Background(), logger.NewMockClient(), ssConfig,
			[]string{redisSecretName}, "service-"+strconv.Itoa(i), "token")
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return renewalGoroutines() == 0 }, 2*time.Second, 50*time.Millisecond,
		"each seedKnownSecrets call should stop its token renewal goroutine")
}

func renewalGoroutines() int {
	// grow the buffer until the full goroutine dump fits, so no stack is missed
	for buf := make([]byte, 1<<16); ; buf = make([]byte, 2*len(buf)) {
		if n := runtime.Stack(buf, true); n < len(buf) {
			return strings.Count(string(buf[:n]), "doTokenRefreshPeriodically")
		}
	}
}
