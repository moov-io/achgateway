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

package service

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/moov-io/base/log"
)

// SignalError is sent to the termination listener when the process receives
// an operating system signal, such as SIGTERM from `docker stop`.
type SignalError struct {
	Signal os.Signal
}

func (e SignalError) Error() string {
	return e.Signal.String()
}

func NewTerminationListener() chan error {
	errs := make(chan error)
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
		errs <- SignalError{Signal: <-c}
	}()

	return errs
}

// AwaitTermination waits for a signal or a server error. A normal stop from a
// signal is logged at info level. Any other error is logged at fatal level.
func AwaitTermination(logger log.Logger, terminationListener chan error) error {
	if err := <-terminationListener; err != nil {
		var sigErr SignalError
		if errors.As(err, &sigErr) {
			logger.Info().Logf("received signal %v, shutting down", sigErr.Signal)
			return fmt.Errorf("terminated by signal: %w", err)
		}
		return logger.Fatal().LogErrorf("Terminated: %v", err).Err()
	}
	return nil
}
