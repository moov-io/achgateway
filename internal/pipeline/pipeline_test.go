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

package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/moov-io/achgateway/internal/files"
	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/achgateway/internal/shards"
	"github.com/moov-io/achgateway/internal/storage"
	"github.com/moov-io/base/log"

	"github.com/stretchr/testify/require"
)

// A failed start must not leave shard aggregators running. The process exits after
// the error, and an aggregator could be in the middle of a cutoff.
func TestStart__FailedStartDoesNotRunAggregators(t *testing.T) {
	buf, logger := log.NewBufferLogger()

	conf := &service.Config{
		Inbound: service.Inbound{
			Kafka: &service.KafkaConfig{
				Brokers: []string{"127.0.0.1:1"}, // nothing listens on this port
				Group:   "group",
				Topic:   "topic",
			},
		},
		Sharding: service.Sharding{
			Shards: []service.Shard{
				{
					Name: "testing",
					Cutoffs: service.Cutoffs{
						Timezone: "America/New_York",
						Windows:  []string{"12:00"},
					},
					OutboundFilenameTemplate: `{{ .ShardName }}-{{ date "150405.00000" }}.ach`,
					UploadAgent:              "mock",
				},
			},
			Default: "testing",
		},
		Upload: service.UploadAgents{
			Agents: []service.UploadAgent{{ID: "mock", Mock: &service.MockAgent{}}},
			Merging: service.Merging{
				Storage: storage.Config{
					Filesystem: storage.FilesystemConfig{Directory: t.TempDir()},
				},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	receiver, err := Start(ctx, logger, conf, shards.NewInMemoryRepository(), &files.MockRepository{}, nil)
	require.Error(t, err)
	require.Nil(t, receiver)
	require.ErrorContains(t, err, "creating stream subscription")

	// A running aggregator logs this line when its context is canceled.
	cancel()
	time.Sleep(300 * time.Millisecond)
	require.NotContains(t, buf.String(), "shutting down xfer aggregation")
}
