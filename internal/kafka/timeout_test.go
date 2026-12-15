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
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/base/log"

	"github.com/stretchr/testify/require"
)

func TestOpenWithTimeout(t *testing.T) {
	t.Run("returns the result", func(t *testing.T) {
		got, err := openWithTimeout("topic", []string{"b:1"}, time.Second, func() (string, error) {
			return "ok", nil
		}, nil)
		require.NoError(t, err)
		require.Equal(t, "ok", got)
	})

	t.Run("zero timeout waits for the result", func(t *testing.T) {
		got, err := openWithTimeout("topic", []string{"b:1"}, 0, func() (string, error) {
			time.Sleep(100 * time.Millisecond)
			return "slow", nil
		}, nil)
		require.NoError(t, err)
		require.Equal(t, "slow", got)
	})

	t.Run("times out and closes the late result", func(t *testing.T) {
		release := make(chan struct{})
		var closed atomic.Bool
		done := make(chan struct{})

		got, err := openWithTimeout("topic foo", []string{"b:1"}, 50*time.Millisecond, func() (string, error) {
			<-release
			return "late", nil
		}, func(string) {
			closed.Store(true)
			close(done)
		})
		require.Error(t, err)
		require.Empty(t, got)
		require.Contains(t, err.Error(), "timed out after 50ms")
		require.Contains(t, err.Error(), "topic foo")

		close(release)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("late result was not closed")
		}
		require.True(t, closed.Load())
	})
}

// silentBroker accepts TCP connections and never answers them.
func silentBroker(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })

	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, conn := range conns {
			conn.Close()
		}
	})

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	return ln.Addr().String()
}

func TestOpen__BrokerDoesNotAnswer(t *testing.T) {
	prev := connectTimeout
	connectTimeout = 500 * time.Millisecond
	t.Cleanup(func() { connectTimeout = prev })

	cfg := &service.KafkaConfig{
		Brokers: []string{silentBroker(t)},
		Group:   "group",
		Topic:   "topic",
	}

	start := time.Now()
	topic, err := OpenTopic(log.NewNopLogger(), cfg)
	require.Error(t, err)
	require.Nil(t, topic)
	require.Contains(t, err.Error(), "timed out")
	require.Less(t, time.Since(start), 10*time.Second)

	start = time.Now()
	sub, err := OpenSubscription(log.NewNopLogger(), cfg)
	require.Error(t, err)
	require.Nil(t, sub)
	require.Contains(t, err.Error(), "timed out")
	require.Less(t, time.Since(start), 10*time.Second)

	// OpenTopicNoTimeout is for a running service, so it has no connect timeout.
	noTimeout := make(chan error, 1)
	go func() {
		topic, err := OpenTopicNoTimeout(log.NewNopLogger(), cfg)
		if topic != nil {
			_ = topic.Shutdown(context.Background())
		}
		noTimeout <- err
	}()
	select {
	case err := <-noTimeout:
		t.Fatalf("OpenTopicNoTimeout returned early: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}

	// ReopenSubscription is for a running service, so it has no connect timeout.
	reopened := make(chan error, 1)
	go func() {
		sub, err := ReopenSubscription(log.NewNopLogger(), cfg)
		if sub != nil {
			_ = sub.Shutdown(context.Background())
		}
		reopened <- err
	}()
	select {
	case err := <-reopened:
		t.Fatalf("ReopenSubscription returned early: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}
}
