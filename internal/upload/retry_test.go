// Licensed to The Moov Authors under one or more contributor
// license agreements. See the NOTICE file distributed with
// this work for additional information regarding copyright
// ownership. The Moov Authors licenses this file to you under
// the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package upload

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/base/log"

	"github.com/stretchr/testify/require"
)

// failingAgent returns err for the first failures calls and then succeeds.
type failingAgent struct {
	MockAgent

	err      error
	failures int
	calls    int
}

func (a *failingAgent) next() error {
	a.calls++
	if a.calls <= a.failures {
		return a.err
	}
	return nil
}

func (a *failingAgent) GetInboundFiles(_ context.Context) ([]string, error) {
	return []string{"inbound/file.ach"}, a.next()
}

func (a *failingAgent) UploadFile(_ context.Context, _ File) error {
	return a.next()
}

func (a *failingAgent) Delete(_ context.Context, _ string) error {
	return a.next()
}

func (a *failingAgent) ReadFile(_ context.Context, path string) (*File, error) {
	return &File{Filepath: path}, a.next()
}

func TestRetryAgent(t *testing.T) {
	const maxRetries = 2

	operations := map[string]func(Agent) error{
		"list": func(agent Agent) error {
			_, err := agent.GetInboundFiles(t.Context())
			return err
		},
		"upload": func(agent Agent) error {
			return agent.UploadFile(t.Context(), File{
				Filepath: "file.ach",
				Contents: io.NopCloser(strings.NewReader("contents")),
			})
		},
		"delete": func(agent Agent) error {
			return agent.Delete(t.Context(), "inbound/file.ach")
		},
		"read": func(agent Agent) error {
			_, err := agent.ReadFile(t.Context(), "inbound/file.ach")
			return err
		},
	}

	errDenied := errors.New("permission denied")

	cases := []struct {
		name          string
		err           error
		failures      int
		expectedErr   error
		expectedCalls int
	}{
		{
			name:          "success",
			expectedCalls: 1,
		},
		{
			name:          "permanent error is returned without retrying",
			err:           errDenied,
			failures:      10,
			expectedErr:   errDenied,
			expectedCalls: 1,
		},
		{
			name:          "temporary error is retried",
			err:           os.ErrDeadlineExceeded,
			failures:      1,
			expectedCalls: 2,
		},
		{
			name:          "temporary error is returned after the last retry",
			err:           os.ErrDeadlineExceeded,
			failures:      10,
			expectedErr:   os.ErrDeadlineExceeded,
			expectedCalls: 1 + maxRetries,
		},
	}
	for _, tc := range cases {
		for name, operation := range operations {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				underlying := &failingAgent{err: tc.err, failures: tc.failures}
				agent, err := newRetryAgent(log.NewTestLogger(), underlying, &service.UploadRetry{
					Interval:   time.Millisecond,
					MaxRetries: maxRetries,
				})
				require.NoError(t, err)

				require.ErrorIs(t, operation(agent), tc.expectedErr)
				require.Equal(t, tc.expectedCalls, underlying.calls)
			})
		}
	}
}
