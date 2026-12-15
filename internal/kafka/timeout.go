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

package kafka

import (
	"fmt"
	"time"
)

// connectTimeout is how long OpenTopic and OpenSubscription wait for the
// first connection to the Kafka brokers. When the brokers do not answer in
// this time, the open call returns an error so the process can exit.
// The NoTimeout and Reopen variants are for a running service and wait without a limit.
var connectTimeout = 30 * time.Second

type openResult[T any] struct {
	value T
	err   error
}

// openWithTimeout runs open and waits up to timeout for it to return.
// If open finishes after the timeout, the late result is closed with closer.
// A timeout of zero or less waits without a limit.
func openWithTimeout[T any](what string, brokers []string, timeout time.Duration, open func() (T, error), closer func(T)) (T, error) {
	if timeout <= 0 {
		return open()
	}

	results := make(chan openResult[T], 1)
	go func() {
		value, err := open()
		results <- openResult[T]{value: value, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case res := <-results:
		return res.value, res.err
	case <-timer.C:
		go func() {
			if res := <-results; res.err == nil && closer != nil {
				closer(res.value)
			}
		}()
		var zero T
		return zero, fmt.Errorf("timed out after %v while connecting to kafka brokers %v to open %s", timeout, brokers, what)
	}
}
