// generated-from:1707fd7fce48bdd1cbfbbd9efcc7347ad3bdc8b6b8286d28dde59f4d919c4df0 DO NOT REMOVE, DO UPDATE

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

package service_test

import (
	"errors"
	"syscall"
	"testing"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/base/log"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTermination(t *testing.T) {
	listener := service.NewTerminationListener()
	err := make(chan error)
	go func() {
		err <- service.AwaitTermination(log.NewTestLogger(), listener)
	}()
	listener <- errors.New("foo")

	got := <-err
	require.Error(t, got)
	assert.Contains(t, got.Error(), "Terminated: foo")
}

func TestTermination__Signal(t *testing.T) {
	buf, logger := log.NewBufferLogger()

	listener := make(chan error, 1)
	listener <- service.SignalError{Signal: syscall.SIGTERM}

	err := service.AwaitTermination(logger, listener)
	require.Error(t, err)
	require.ErrorAs(t, err, &service.SignalError{})

	out := buf.String()
	assert.Contains(t, out, "received signal terminated, shutting down")
	assert.Contains(t, out, "level=info")
	assert.NotContains(t, out, "level=fatal")
}

func TestTermination__ServerError(t *testing.T) {
	buf, logger := log.NewBufferLogger()

	listener := make(chan error, 1)
	listener <- errors.New("problem starting http")

	err := service.AwaitTermination(logger, listener)
	require.Error(t, err)
	assert.Contains(t, buf.String(), "level=fatal")
}
