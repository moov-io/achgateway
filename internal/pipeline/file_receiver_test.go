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
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moov-io/ach"
	"github.com/moov-io/achgateway/internal/events"
	"github.com/moov-io/achgateway/internal/files"
	"github.com/moov-io/achgateway/internal/incoming"
	"github.com/moov-io/achgateway/internal/incoming/stream"
	"github.com/moov-io/achgateway/internal/incoming/stream/streamtest"
	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/achgateway/internal/shards"
	"github.com/moov-io/achgateway/internal/storage"
	"github.com/moov-io/achgateway/pkg/compliance"
	"github.com/moov-io/achgateway/pkg/models"
	"github.com/moov-io/base"
	"github.com/moov-io/base/database"
	"github.com/moov-io/base/log"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gocloud.dev/pubsub"
)

type failingEmitter struct {
	err    error
	called atomic.Bool
}

func (e *failingEmitter) Send(context.Context, models.Event) error {
	e.called.Store(true)
	return e.err
}

type TestFileReceiver struct {
	*FileReceiver

	MergingDir string
	Publisher  stream.Publisher
	Events     *events.MockEmitter

	shardRepo shards.Repository
}

func (fr *TestFileReceiver) TriggerCutoff(t *testing.T) {
	t.Helper()

	agg, exists := fr.shardAggregators["testing"]
	if !exists {
		t.Fatal("testing shard not found")
	}

	waiter := manuallyTriggeredCutoff{
		C: make(chan error, 1),
	}
	agg.cutoffTrigger <- waiter
}

func testFileReceiver(t *testing.T) *TestFileReceiver {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test via -short")
	}

	ctx := context.Background()
	logger := log.NewTestLogger()

	dir := t.TempDir()
	conf := &service.Config{
		Inbound: service.Inbound{
			InMem: &service.InMemory{
				URL: "mem://" + t.Name(),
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
				{
					Name: "SD-live-odfi",
					Cutoffs: service.Cutoffs{
						Timezone: "America/Chicago",
						Windows:  []string{"5:00"},
					},
					OutboundFilenameTemplate: `{{ .ShardName }}-{{ date "150405.00000" }}.ach`,
					UploadAgent:              "mock",
				},
			},
			Default: "testing",
		},
		Upload: service.UploadAgents{
			Agents: []service.UploadAgent{
				{
					ID:   "mock",
					Mock: &service.MockAgent{},
				},
			},
			Merging: service.Merging{
				Storage: storage.Config{
					Filesystem: storage.FilesystemConfig{
						Directory: dir,
					},
				},
			},
		},
	}

	shardRepo := shards.NewInMemoryRepository()
	shardRepo.Add(service.ShardMapping{ShardKey: "testing", ShardName: "testing"}, database.NopInTx)

	fileRepo := &files.MockRepository{}

	filesTopic, _ := streamtest.InmemStream(t)
	fileReceiver, err := Start(ctx, logger, conf, shardRepo, fileRepo, nil)
	require.NoError(t, err)
	t.Cleanup(func() { fileReceiver.Shutdown() })

	var eventEmitter *events.MockEmitter
	if emitter, ok := fileReceiver.eventEmitter.(*events.MockEmitter); ok {
		eventEmitter = emitter
	}

	return &TestFileReceiver{
		FileReceiver: fileReceiver,
		MergingDir:   dir,
		Publisher:    filesTopic,
		Events:       eventEmitter,
		shardRepo:    shardRepo,
	}
}

func processMessageWithFile(t *testing.T, fr *TestFileReceiver, file *ach.File) error {
	t.Helper()

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)

	pub, sub := streamtest.InmemStream(t)
	err = pub.Send(context.Background(), &pubsub.Message{Body: bs})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	msg, err := sub.Receive(ctx)
	require.NoError(t, err)
	defer msg.Ack()

	return fr.processMessage(context.Background(), msg)
}

func TestFileReceiver__InvalidQueueFile(t *testing.T) {
	fr := testFileReceiver(t)

	file, err := ach.ReadFile(filepath.Join("..", "incoming", "odfi", "testdata", "return-no-batch-controls.ach"))
	require.ErrorContains(t, err, ach.ErrFileHeader.Error())

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)

	err = fr.Publisher.Send(context.Background(), &pubsub.Message{
		Body: bs,
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return len(fr.Events.Sent()) >= 1
	}, 1*time.Second, 100*time.Millisecond)

	event := fr.Events.Sent()[0]
	require.Equal(t, "InvalidQueueFile", event.Type)
	require.Equal(t, "*models.InvalidQueueFile", fmt.Sprintf("%T", event.Event))

	iqf, ok := event.Event.(*models.InvalidQueueFile)
	require.True(t, ok)
	require.Contains(t, iqf.Error, "reading QueueACHFile failed: ImmediateDestination")
}

// gatedSubscription hands out a message only after its gate opens, even when ctx
// is done by then. This is the case where Receive has taken a message off its
// queue just as the receive loop cancels ctx to move on to the next message.
type gatedSubscription struct {
	stream.Subscription
	gate chan struct{}
}

func (s *gatedSubscription) Receive(ctx context.Context) (*pubsub.Message, error) {
	<-s.gate
	return s.Subscription.Receive(context.Background())
}

func TestFileReceiver__handleMessageKeepsMessageReceivedAtCancel(t *testing.T) {
	emitter := &events.MockEmitter{}
	fr := &FileReceiver{
		logger:       log.NewTestLogger(),
		cfg:          &service.Config{},
		eventEmitter: emitter,
	}

	file, err := ach.ReadFile(filepath.Join("..", "incoming", "odfi", "testdata", "return-no-batch-controls.ach"))
	require.ErrorContains(t, err, ach.ErrFileHeader.Error())

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)

	pub, sub := streamtest.InmemStream(t)
	require.NoError(t, pub.Send(context.Background(), &pubsub.Message{Body: bs}))

	gated := &gatedSubscription{Subscription: sub, gate: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	out := fr.handleMessage(ctx, gated)

	// The receive loop cancels ctx (for example after a message arrived on the other
	// subscription) just before Receive hands over the message it has taken.
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(gated.gate)

	// The message was received, so it must be processed and not dropped.
	require.Eventually(t, func() bool {
		return len(emitter.Sent()) >= 1
	}, 2*time.Second, 10*time.Millisecond)
	require.Equal(t, "InvalidQueueFile", emitter.Sent()[0].Type)

	select {
	case err := <-out:
		require.ErrorContains(t, err, "reading QueueACHFile failed")
	case <-time.After(2 * time.Second):
		t.Fatal("handleMessage did not report the processed message")
	}
}

func TestFileReceiver__handleMessageWaitsWhenSubscriptionIsShutdown(t *testing.T) {
	fr := &FileReceiver{
		logger:       log.NewTestLogger(),
		cfg:          &service.Config{},
		eventEmitter: &events.MockEmitter{},
	}

	_, sub := streamtest.InmemStream(t)
	require.NoError(t, sub.Shutdown(context.Background()))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start counts each value on out as a handled file and then calls handleMessage
	// again. A shut down subscription fails each Receive at once, so a value here
	// while ctx is still active would make Start loop without pause.
	out := fr.handleMessage(ctx, sub)
	select {
	case err := <-out:
		t.Fatalf("handleMessage completed while ctx was active: %v", err)
	case <-time.After(250 * time.Millisecond):
	}

	// Canceling ctx does not turn the failed receive into a handled file either.
	cancel()
	select {
	case err := <-out:
		t.Fatalf("handleMessage reported a file after ctx was canceled: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestFileReceiver__InvalidQueueFile_ProducerErr(t *testing.T) {
	fr := testFileReceiver(t)

	emitter := &failingEmitter{err: errors.New("event emitter failed")}
	fr.eventEmitter = emitter

	file, err := ach.ReadFile(filepath.Join("..", "incoming", "odfi", "testdata", "return-no-batch-controls.ach"))
	require.ErrorContains(t, err, ach.ErrFileHeader.Error())

	err = processMessageWithFile(t, fr, file)
	require.ErrorContains(t, err, "problem producing InvalidQueueFile")
	require.True(t, emitter.called.Load())
	require.Empty(t, fr.Events.Sent())
}

func TestFileReceiver__InvalidACHFile_ProducerErr(t *testing.T) {
	fr := testFileReceiver(t)

	emitter := &failingEmitter{err: errors.New("event emitter failed")}
	fr.eventEmitter = emitter

	mockRepo, ok := fr.fileRepository.(*files.MockRepository)
	require.True(t, ok)
	mockRepo.Err = errors.New("record failed")

	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	err = processMessageWithFile(t, fr, file)
	require.ErrorContains(t, err, "problem producing InvalidQueueFile after processing file")
	require.True(t, emitter.called.Load())
	require.Empty(t, fr.Events.Sent())
}

func TestFileReceiver__getAggregator(t *testing.T) {
	fr := testFileReceiver(t)

	ctx := context.Background()
	agg := fr.getAggregator(ctx, "testing")
	require.NotNil(t, agg)

	mapping := service.ShardMapping{
		ShardKey:  "SD-" + uuid.NewString(),
		ShardName: "SD-live-odfi",
	}
	err := fr.shardRepo.Add(mapping, database.NopInTx)
	require.NoError(t, err)

	foundKey := fr.getAggregator(ctx, mapping.ShardKey)
	require.Equal(t, "SD-live-odfi", foundKey.shard.Name)

	foundName := fr.getAggregator(ctx, mapping.ShardName)
	require.Equal(t, foundKey, foundName)
}

func TestFileReceiver__shouldAutocommit(t *testing.T) {
	fr := testFileReceiver(t)

	// Ensure the setup is as we expect
	require.Nil(t, fr.cfg.Inbound.Kafka)
	require.False(t, fr.shouldAutocommit())

	// Set a config with AutoCommit disabled
	fr.cfg.Inbound.Kafka = &service.KafkaConfig{
		AutoCommit: false,
	}
	require.False(t, fr.shouldAutocommit())

	// Set .AutoCommit to true
	fr.cfg.Inbound.Kafka.AutoCommit = true
	require.True(t, fr.shouldAutocommit())
}

func TestFileReceiver__contains(t *testing.T) {
	err := errors.New("pubsub (code=Unknown): write tcp 10.100.53.92:45360->12.132.211.32:2222: write: broken pipe")

	require.True(t, contains(err, "write: "))
	require.True(t, contains(err, "pubsub"))

	require.False(t, contains(err, "connect: "))
	require.False(t, contains(err, "EOF"))
}

func TestFileReceiver_AcceptFileErr(t *testing.T) {
	fr := testFileReceiver(t)

	m, ok := fr.shardAggregators["testing"].merger.(*filesystemMerging)
	require.True(t, ok)

	ms := &storage.MockStorage{
		WriteFileErr: errors.New("bad thing"),
	}
	m.storage = ms

	// queue a file
	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)

	err = fr.Publisher.Send(context.Background(), &pubsub.Message{
		Body: bs,
	})
	require.NoError(t, err)

	// We should see an error, but can clear ms.WriteFileErr and retry
	// TODO(adam):
}

func TestProcessACHFile_NoAggregatorResponds(t *testing.T) {
	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	responses := make(chan incoming.QueueACHFileResponse, 1)
	fr := &FileReceiver{
		logger:             log.NewTestLogger(),
		shardRepository:    shards.NewInMemoryRepository(),
		shardAggregators:   map[string]*aggregator{},
		fileRepository:     &files.MockRepository{},
		QueueFileResponses: responses,
	}

	err = fr.processACHFile(context.Background(), incoming.ACHFile{
		FileID:   "f6",
		ShardKey: "foo",
		File:     file,
	})
	require.EqualError(t, err, "no aggregator for shard key foo found")

	select {
	case resp := <-responses:
		require.Equal(t, "f6", resp.FileID)
		require.Equal(t, "foo", resp.ShardKey)
		require.Equal(t, "no aggregator for shard key foo found", resp.Error)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for QueueACHFileResponse; missing aggregator used to hang HTTP callers")
	}
}

func TestProcessACHFile_ADVFileResponds(t *testing.T) {
	merging, _ := testMergingSetup(t, service.Shard{Name: "testing"})
	responses := make(chan incoming.QueueACHFileResponse, 1)
	fr := &FileReceiver{
		logger:          log.NewTestLogger(),
		shardRepository: shards.NewInMemoryRepository(),
		shardAggregators: map[string]*aggregator{
			"testing": {
				logger: log.NewTestLogger(),
				shard:  service.Shard{Name: "testing"},
				merger: merging,
			},
		},
		fileRepository:     &files.MockRepository{},
		QueueFileResponses: responses,
	}

	err := fr.processACHFile(context.Background(), incoming.ACHFile{
		FileID:   "adv",
		ShardKey: "testing",
		File:     advFile(t),
	})
	require.ErrorContains(t, err, "ADV files are not supported")

	// HTTP callers wait for this response until they time out.
	select {
	case resp := <-responses:
		require.Equal(t, "adv", resp.FileID)
		require.Equal(t, "testing", resp.ShardKey)
		require.Contains(t, resp.Error, "ADV files are not supported")
	default:
		t.Fatal("no QueueACHFileResponse was sent")
	}
}

func advFile(t *testing.T) *ach.File {
	t.Helper()

	bh := ach.NewBatchHeader()
	bh.ServiceClassCode = ach.AutomatedAccountingAdvices
	bh.StandardEntryClassCode = ach.ADV
	bh.CompanyName = "Company Name"
	bh.CompanyIdentification = "121042882"
	bh.CompanyEntryDescription = "Accounting"
	bh.ODFIIdentification = "12104288"
	bh.OriginatorStatusCode = 0

	entry := ach.NewADVEntryDetail()
	entry.TransactionCode = ach.CreditForDebitsOriginated
	entry.SetRDFI("231380104")
	entry.DFIAccountNumber = "744-5678-99"
	entry.Amount = 50000
	entry.AdviceRoutingNumber = "121042882"
	entry.FileIdentification = "11131"
	entry.IndividualName = "Name"
	entry.ACHOperatorRoutingNumber = "01100001"
	entry.JulianDay = 50
	entry.SequenceNumber = 1

	batch := ach.NewBatchADV(bh)
	batch.AddADVEntry(entry)
	require.NoError(t, batch.Create())

	file := ach.NewFile()
	file.SetHeader(ach.NewFileHeader())
	file.Header.ImmediateDestination = "231380104"
	file.Header.ImmediateOrigin = "121042882"
	file.Header.FileCreationDate = "261224"
	file.Header.ImmediateDestinationName = "Federal Reserve Bank"
	file.Header.ImmediateOriginName = "My Bank Name"
	file.AddBatch(batch)
	require.NoError(t, file.Create())
	return file
}

func TestGetAggregator_UsesConfigMappings(t *testing.T) {
	fr := &FileReceiver{
		logger:           log.NewTestLogger(),
		defaultShardName: "testing",
		shardRepository: shards.NewInMemoryRepository(service.ShardMapping{
			ShardKey:  "foo",
			ShardName: "testing",
		}),
		shardAggregators: map[string]*aggregator{
			"testing": {shard: service.Shard{Name: "testing"}},
		},
	}

	agg := fr.getAggregator(context.Background(), "foo")
	require.NotNil(t, agg)
	require.Equal(t, "testing", agg.shard.Name)
}

func cancelReceiver(merger *MockXferMerging, repo *files.MockRepository, emitter *events.MockEmitter) *FileReceiver {
	return &FileReceiver{
		logger:           log.NewTestLogger(),
		defaultShardName: "testing",
		shardRepository: shards.NewInMemoryRepository(service.ShardMapping{
			ShardKey:  "foo",
			ShardName: "testing",
		}),
		shardAggregators: map[string]*aggregator{
			"testing": {
				logger:       log.NewTestLogger(),
				shard:        service.Shard{Name: "testing"},
				merger:       merger,
				eventEmitter: emitter,
			},
		},
		fileRepository:        repo,
		eventEmitter:          emitter,
		CancellationResponses: make(chan models.FileCancellationResponse, 1),
	}
}

func requireCancellationEvent(t *testing.T, emitter *events.MockEmitter, fileID, shardKey string, successful bool) {
	t.Helper()

	sent := emitter.Sent()
	require.Len(t, sent, 1)
	response, ok := sent[0].Event.(*models.FileCancellationResponse)
	require.True(t, ok, "got %T", sent[0].Event)
	require.Equal(t, fileID, response.FileID)
	require.Equal(t, shardKey, response.ShardKey)
	require.Equal(t, successful, response.Successful)
}

func TestCancelACHFile_NoAggregatorEmitsFailure(t *testing.T) {
	emitter := &events.MockEmitter{}
	fr := cancelReceiver(&MockXferMerging{}, &files.MockRepository{}, emitter)
	delete(fr.shardAggregators, "testing")

	err := fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f1", ShardKey: "foo"})
	require.EqualError(t, err, "no aggregator for shard key foo found")

	requireCancellationEvent(t, emitter, "f1", "foo", false)
	require.False(t, (<-fr.CancellationResponses).Successful)
}

func TestCancelACHFile_RecordErrorEmitsFailure(t *testing.T) {
	emitter := &events.MockEmitter{}
	merger := &MockXferMerging{}
	fr := cancelReceiver(merger, &files.MockRepository{Err: errors.New("db down")}, emitter)

	err := fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f2", ShardKey: "foo"})
	require.ErrorContains(t, err, "problem recording cancellation: db down")

	requireCancellationEvent(t, emitter, "f2", "foo", false)
	require.Empty(t, emitter.Sent()[0].Event.(*models.FileCancellationResponse).Reason)
	require.Nil(t, merger.LatestCancel)
}

func TestCancelACHFile_MergerErrorEmitsFailure(t *testing.T) {
	emitter := &events.MockEmitter{}
	fr := cancelReceiver(&MockXferMerging{Err: errors.New("rename failed")}, &files.MockRepository{}, emitter)

	err := fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f3", ShardKey: "foo"})
	require.ErrorContains(t, err, "problem canceling file: rename failed")

	requireCancellationEvent(t, emitter, "f3", "foo", false)
	require.Empty(t, fr.CancellationResponses)
}

func TestCancelACHFile_EmitFailureIsReturnedWithOriginalError(t *testing.T) {
	emitter := &events.MockEmitter{}
	emitter.SetSendError(errors.New("kafka down"))
	fr := cancelReceiver(&MockXferMerging{Err: errors.New("rename failed")}, &files.MockRepository{}, emitter)

	err := fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f4", ShardKey: "foo"})
	require.ErrorContains(t, err, "rename failed")
	require.ErrorContains(t, err, "problem emitting failed file cancellation response: kafka down")
}

func TestCancelACHFile_SuccessEmitsOnlyTheResponse(t *testing.T) {
	emitter := &events.MockEmitter{}
	merger := &MockXferMerging{
		CancellationResponse: incoming.FileCancellationResponse{FileID: "f5", ShardKey: "foo", Successful: true},
	}
	fr := cancelReceiver(merger, &files.MockRepository{}, emitter)

	require.NoError(t, fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f5", ShardKey: "foo"}))

	requireCancellationEvent(t, emitter, "f5", "foo", true)
	require.True(t, (<-fr.CancellationResponses).Successful)
}

func TestCancelACHFile_NotFoundEmitsReason(t *testing.T) {
	found, missing := true, false
	tests := []struct {
		name       string
		repo       *files.MockRepository
		successful bool
		wantReason string
		wantLookup bool
	}{
		{"file was accepted before", &files.MockRepository{Found: &found}, false, models.CancellationReasonAlreadyProcessed, true},
		{"file was never received", &files.MockRepository{Found: &missing}, false, models.CancellationReasonNotReceived, true},
		{"lookup fails", &files.MockRepository{ExistsErr: errors.New("db down")}, false, "", true},
		{"no files database", &files.MockRepository{}, false, "", true},
		{"successful cancel skips lookup", &files.MockRepository{ExistsErr: errors.New("should not lookup")}, true, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			emitter := &events.MockEmitter{}
			merger := &MockXferMerging{
				CancellationResponse: incoming.FileCancellationResponse{FileID: "f7", ShardKey: "foo", Successful: tc.successful},
			}
			fr := cancelReceiver(merger, tc.repo, emitter)

			require.NoError(t, fr.cancelACHFile(context.Background(), &models.CancelACHFile{FileID: "f7", ShardKey: "foo"}))

			requireCancellationEvent(t, emitter, "f7", "foo", tc.successful)
			sent := emitter.Sent()
			require.Equal(t, tc.wantReason, sent[0].Event.(*models.FileCancellationResponse).Reason)
			require.Equal(t, tc.wantReason, (<-fr.CancellationResponses).Reason)
			if tc.wantLookup {
				require.Equal(t, 1, tc.repo.ExistsCalls)
			} else {
				require.Equal(t, 0, tc.repo.ExistsCalls)
			}
		})
	}
}

func TestCancelACHFile_MissingIDsEmitNothing(t *testing.T) {
	for name, cancel := range map[string]*models.CancelACHFile{
		"nil":          nil,
		"no file id":   {ShardKey: "foo"},
		"no shard key": {FileID: "f6"},
	} {
		t.Run(name, func(t *testing.T) {
			emitter := &events.MockEmitter{}
			fr := cancelReceiver(&MockXferMerging{}, &files.MockRepository{}, emitter)

			require.EqualError(t, fr.cancelACHFile(context.Background(), cancel), "missing fileID or shardKey")
			require.Empty(t, emitter.Sent())
		})
	}
}

// receiveTestMessage sends body to an in-memory subscription and returns the
// received message.
func receiveTestMessage(t *testing.T, body []byte) *pubsub.Message {
	t.Helper()

	pub, sub := streamtest.InmemStream(t)
	require.NoError(t, pub.Send(context.Background(), &pubsub.Message{Body: body}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msg, err := sub.Receive(ctx)
	require.NoError(t, err)
	return msg
}

// messageAcked reports if the message was acknowledged. gocloud.dev does not
// export this state, but it panics when Ack is called twice. So a panic shows
// that the message was acknowledged before. This call acknowledges a message
// that was not acknowledged before.
func messageAcked(msg *pubsub.Message) (acked bool) {
	defer func() {
		if recover() != nil {
			acked = true
		}
	}()
	msg.Ack()
	return false
}

func TestProcessMessage_AcksRejectedMessages(t *testing.T) {
	cases := map[string]string{
		"missing event type": `{"id":"f1","shardKey":"testing"}`,
		"unknown event type": `{"type":"Bogus","event":{"id":"f1","shardKey":"testing"}}`,
		"not json":           `this is not json`,
	}
	for name, body := range cases {
		fr := testFileReceiver(t)

		msg := receiveTestMessage(t, []byte(body))
		err := fr.processMessage(context.Background(), msg)
		if name == "not json" {
			require.NoError(t, err, name)
		} else {
			require.Error(t, err, name)
		}

		require.True(t, messageAcked(msg), "%s: rejected message was not acknowledged", name)
	}
}

func TestProcessMessage_KeepsInvalidQueueFileMessage(t *testing.T) {
	fr := testFileReceiver(t)

	bs := invalidQueueFileBody(t)

	msg := receiveTestMessage(t, bs)
	err := fr.processMessage(context.Background(), msg)
	require.Error(t, err)

	require.False(t, messageAcked(msg), "invalid file message was acknowledged")
}

func TestProcessMessage_KeepsMessageWhenInvalidQueueFileEventFails(t *testing.T) {
	fr := testFileReceiver(t)
	fr.eventEmitter = &failingEmitter{err: errors.New("event emitter failed")}

	bs := invalidQueueFileBody(t)

	msg := receiveTestMessage(t, bs)
	err := fr.processMessage(context.Background(), msg)
	require.ErrorContains(t, err, "problem producing InvalidQueueFile")

	require.False(t, messageAcked(msg), "message was acknowledged before the InvalidQueueFile event was sent")
}

func invalidQueueFileBody(t *testing.T) []byte {
	t.Helper()

	file, err := ach.ReadFile(filepath.Join("..", "incoming", "odfi", "testdata", "return-no-batch-controls.ach"))
	require.ErrorContains(t, err, ach.ErrFileHeader.Error())

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)
	return bs
}

func TestProcessMessage_AcksMoreRejectedMessages(t *testing.T) {
	cases := map[string][]byte{
		"known but unhandled event type":  []byte(`{"type":"IncomingFile","event":{}}`),
		"cancel without ids":              []byte(`{"type":"CancelACHFile","event":{}}`),
		"cancel with unreadable body":     []byte(`{"type":"CancelACHFile","event":"oops"}`),
		"cancel with wrong shardKey type": []byte(`{"type":"CancelACHFile","event":{"id":"f1","shardKey":123}}`),
	}
	for name, body := range cases {
		fr := testFileReceiver(t)

		msg := receiveTestMessage(t, body)
		err := fr.processMessage(context.Background(), msg)
		require.Error(t, err, name)

		require.True(t, messageAcked(msg), "%s: rejected message was not acknowledged", name)
	}
}

func TestProcessMessage_AcksADVFile(t *testing.T) {
	fr := testFileReceiver(t)
	emitter := &events.MockEmitter{}
	fr.eventEmitter = emitter

	msg := receiveTestMessage(t, advQueueFileBody(t))
	err := fr.processMessage(context.Background(), msg)
	require.ErrorContains(t, err, "ADV files are not supported")

	sent := emitter.Sent()
	require.Len(t, sent, 1)
	invalid, ok := sent[0].Event.(*models.InvalidQueueFile)
	require.True(t, ok, "unexpected %T", sent[0].Event)
	require.Contains(t, invalid.Error, "ADV files are not supported")

	require.True(t, messageAcked(msg), "rejected ADV message was not acknowledged")
}

func TestProcessMessage_KeepsADVFileWhenInvalidQueueFileEventFails(t *testing.T) {
	fr := testFileReceiver(t)
	fr.eventEmitter = &failingEmitter{err: errors.New("event emitter failed")}

	msg := receiveTestMessage(t, advQueueFileBody(t))
	err := fr.processMessage(context.Background(), msg)
	require.ErrorContains(t, err, "problem producing InvalidQueueFile")

	require.False(t, messageAcked(msg), "message was acknowledged before the InvalidQueueFile event was sent")
}

func advQueueFileBody(t *testing.T) []byte {
	t.Helper()

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     advFile(t),
		},
	})
	require.NoError(t, err)
	return bs
}

func TestProcessMessage_AutoCommitDoesNotAckTwice(t *testing.T) {
	fr := testFileReceiver(t)
	fr.cfg.Inbound.Kafka = &service.KafkaConfig{AutoCommit: true}

	msg := receiveTestMessage(t, []byte(`{"type":"Bogus","event":{}}`))
	var err error
	require.NotPanics(t, func() {
		err = fr.processMessage(context.Background(), msg)
	})
	require.Error(t, err)
	require.True(t, messageAcked(msg))
}

func TestProcessMessage_KeepsMessageAfterTemporaryProcessingError(t *testing.T) {
	fr := testFileReceiver(t)

	m, ok := fr.shardAggregators["testing"].merger.(*filesystemMerging)
	require.True(t, ok)
	m.storage = &storage.MockStorage{WriteFileErr: errors.New("bad thing")}

	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   base.ID(),
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)

	msg := receiveTestMessage(t, bs)
	err = fr.processMessage(context.Background(), msg)
	require.Error(t, err)

	require.False(t, messageAcked(msg), "message with a temporary processing error was acknowledged")
}

func invalidFileIDQueueBody(t *testing.T) []byte {
	t.Helper()

	file, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.QueueACHFile{
			FileID:   `..\payroll-1`,
			ShardKey: "testing",
			File:     file,
		},
	})
	require.NoError(t, err)
	return bs
}

func invalidFileIDCancelBody(t *testing.T) []byte {
	t.Helper()

	bs, err := compliance.Protect(nil, models.Event{
		Event: models.CancelACHFile{
			FileID:   "../payroll-1",
			ShardKey: "testing",
		},
	})
	require.NoError(t, err)
	return bs
}

func TestProcessMessage_AcksInvalidFileID(t *testing.T) {
	queue := func(t *testing.T) {
		fr := testFileReceiver(t)
		emitter := &events.MockEmitter{}
		fr.eventEmitter = emitter

		msg := receiveTestMessage(t, invalidFileIDQueueBody(t))
		err := fr.processMessage(context.Background(), msg)
		require.ErrorIs(t, err, ErrInvalidFileID)

		sent := emitter.Sent()
		require.Len(t, sent, 1)
		invalid, ok := sent[0].Event.(*models.InvalidQueueFile)
		require.True(t, ok, "unexpected %T", sent[0].Event)
		require.Contains(t, invalid.Error, "invalid fileID")

		require.True(t, messageAcked(msg), "rejected message was not acknowledged")
	}

	cancel := func(t *testing.T) {
		fr := testFileReceiver(t)
		emitter := &events.MockEmitter{}
		fr.eventEmitter = emitter

		msg := receiveTestMessage(t, invalidFileIDCancelBody(t))
		err := fr.processMessage(context.Background(), msg)
		require.ErrorIs(t, err, ErrInvalidFileID)

		sent := emitter.Sent()
		require.Len(t, sent, 1)
		resp, ok := sent[0].Event.(*models.FileCancellationResponse)
		require.True(t, ok, "unexpected %T", sent[0].Event)
		require.False(t, resp.Successful)
		require.Equal(t, "../payroll-1", resp.FileID)

		select {
		case resp := <-fr.CancellationResponses:
			require.False(t, resp.Successful)
		default:
			require.Fail(t, "no cancellation response was sent to HTTP callers")
		}

		require.True(t, messageAcked(msg), "rejected message was not acknowledged")
	}
	queue(t)
	cancel(t)
}

func TestProcessMessage_KeepsInvalidFileIDWhenEventFails(t *testing.T) {
	queue := func(t *testing.T) {
		fr := testFileReceiver(t)
		fr.eventEmitter = &failingEmitter{err: errors.New("event emitter failed")}

		msg := receiveTestMessage(t, invalidFileIDQueueBody(t))
		err := fr.processMessage(context.Background(), msg)
		require.ErrorContains(t, err, "problem producing InvalidQueueFile")

		require.False(t, messageAcked(msg), "message was acknowledged before the InvalidQueueFile event was sent")
	}

	cancel := func(t *testing.T) {
		fr := testFileReceiver(t)
		fr.eventEmitter = &failingEmitter{err: errors.New("event emitter failed")}

		msg := receiveTestMessage(t, invalidFileIDCancelBody(t))
		err := fr.processMessage(context.Background(), msg)
		require.ErrorContains(t, err, "problem emitting failed file cancellation response")

		require.False(t, messageAcked(msg), "message was acknowledged before the cancellation event was sent")
	}
	queue(t)
	cancel(t)
}
