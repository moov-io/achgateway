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
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/base/log"

	"github.com/IBM/sarama"
	"gocloud.dev/pubsub"
	"gocloud.dev/pubsub/kafkapubsub"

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

func TestOpen__ConnectTimeout(t *testing.T) {
	prev := connectTimeout
	connectTimeout = 200 * time.Millisecond
	t.Cleanup(func() { connectTimeout = prev })

	// The fake brokers do not answer until the test releases them.
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)

	prevTopic, prevSub := openKafkaTopic, openKafkaSubscription
	t.Cleanup(func() { openKafkaTopic, openKafkaSubscription = prevTopic, prevSub })
	openKafkaTopic = func([]string, *sarama.Config, string, *kafkapubsub.TopicOptions) (*pubsub.Topic, error) {
		<-release
		return nil, errors.New("topic released")
	}
	openKafkaSubscription = func([]string, *sarama.Config, string, []string, *kafkapubsub.SubscriptionOptions) (*pubsub.Subscription, error) {
		<-release
		return nil, errors.New("subscription released")
	}

	cfg := &service.KafkaConfig{
		Brokers: []string{"kafka1:9092"},
		Group:   "group",
		Topic:   "topic",
	}

	// Calls for the start of the service give up after the connect timeout.
	start := time.Now()
	topic, err := OpenTopic(log.NewNopLogger(), cfg)
	require.Nil(t, topic)
	require.ErrorContains(t, err, "timed out")
	require.ErrorContains(t, err, "kafka1:9092")
	require.Less(t, time.Since(start), 5*time.Second)

	start = time.Now()
	sub, err := OpenSubscription(log.NewNopLogger(), cfg)
	require.Nil(t, sub)
	require.ErrorContains(t, err, "timed out")
	require.Less(t, time.Since(start), 5*time.Second)

	// Calls for a running service have no connect timeout, so they keep waiting.
	noTimeout := make(chan error, 2)
	go func() {
		_, err := OpenTopicNoTimeout(log.NewNopLogger(), cfg)
		noTimeout <- err
	}()
	go func() {
		_, err := ReopenSubscription(log.NewNopLogger(), cfg)
		noTimeout <- err
	}()
	select {
	case err := <-noTimeout:
		t.Fatalf("a call without a timeout returned early: %v", err)
	case <-time.After(4 * connectTimeout):
	}

	releaseAll()
	for i := 0; i < 2; i++ {
		select {
		case err := <-noTimeout:
			require.ErrorContains(t, err, "released")
		case <-time.After(5 * time.Second):
			t.Fatal("a call without a timeout did not return after the release")
		}
	}
}
