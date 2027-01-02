// Copyright 2020 The Moov Authors
// Use of this source code is governed by an Apache License
// license that can be found in the LICENSE file.

package notify

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moov-io/achgateway/internal/service"

	"github.com/stretchr/testify/require"

	"github.com/moov-io/ach"
)

func TestEmailSend(t *testing.T) {
	dep := spawnMailslurp(t)

	cfg := &service.Email{
		ID:   "testing",
		From: "noreply@moov.io",
		To: []string{
			"jane@company.com",
		},
		ConnectionURI: fmt.Sprintf("smtps://test:test@localhost:%s/?insecure_skip_verify=true", dep.SMTPPort()),
		CompanyName:   "Moov",
	}

	dialer, err := setupGoMailClient(cfg)
	require.NoError(t, err)
	// Enable SSL for our test container, this breaks if set for production SMTP server.
	// GMail fails to connect if we set this.
	dialer.SSL = strings.HasPrefix(cfg.ConnectionURI, "smtps://")

	msg := &Message{
		Direction: Upload,
		Filename:  "20200529-131400.ach",
		File:      ach.NewFile(),
	}

	body, err := marshalEmail(cfg, msg, true)
	require.NoError(t, err)

	ctx := context.Background()
	if err := sendEmail(ctx, cfg, dialer, msg.Filename, body); err != nil {
		t.Fatal(err)
	}
}

func TestEmail__marshalSubject(t *testing.T) {
	cfg := &service.Email{CompanyName: "Moov"}
	msg := &Message{Direction: Upload}
	filename := "20200529-131400.ach"

	expected := "20200529-131400.ach uploaded by Moov"
	output := marshalSubject(cfg, msg, filename, true)
	require.Equal(t, expected, output)

	expected = "20200529-131400.ach FAILED upload by Moov"
	output = marshalSubject(cfg, msg, filename, false)
	require.Equal(t, expected, output)
}

func TestEmail__marshalDefaultTemplate(t *testing.T) {
	f, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
	require.NoError(t, err)

	tests := []struct {
		desc string
		msg  *Message

		successLine string
		failureLine string
	}{
		{
			desc: "upload with hostname",
			msg: &Message{
				Direction: Upload,
				File:      f,
				Filename:  "20200529-131400.ach",
				Hostname:  "ftp.bank.com:3294",
			},
			successLine: "A file has been uploaded to ftp.bank.com:3294 - 20200529-131400.ach",
			failureLine: "File upload of 20200529-131400.ach FAILED to upload to ftp.bank.com:3294",
		},
		{
			desc: "upload with no hostname",
			msg: &Message{
				Direction: Upload,
				File:      f,
				Filename:  "20200529-131400.ach",
			},
			successLine: "A file has been uploaded - 20200529-131400.ach",
			failureLine: "File upload of 20200529-131400.ach FAILED to upload",
		},
		{
			desc: "download with hostname",
			msg: &Message{
				Direction: Download,
				File:      f,
				Filename:  "20200529-131400.ach",
				Hostname:  "138.34.204.3",
			},
			successLine: "A file has been downloaded from 138.34.204.3 - 20200529-131400.ach",
			failureLine: "File upload of 20200529-131400.ach FAILED to download from 138.34.204.3",
		},
		{
			desc: "download",
			msg: &Message{
				Direction: Download,
				File:      f,
				Filename:  "20200529-131400.ach",
			},
			successLine: "A file has been downloaded - 20200529-131400.ach",
			failureLine: "File upload of 20200529-131400.ach FAILED to download",
		},
	}

	cfg := &service.Email{
		CompanyName: "Moov",
	}

	for _, test := range tests {
		// Simulate .Info()
		contents, err := marshalEmail(cfg, test.msg, true)
		if err != nil {
			t.Fatal(err)
		}

		if testing.Verbose() {
			t.Logf("Info:\n%s", contents)
		}

		require.Contains(t, contents, test.successLine, "Test: "+test.desc)
		require.Contains(t, contents, "Moov")
		require.Contains(t, contents, `Debits:  $105.00`, "Test: "+test.desc)
		require.Contains(t, contents, `Credits: $0.00`, "Test: "+test.desc)
		require.Contains(t, contents, `Batches: 1`, "Test: "+test.desc)
		require.Contains(t, contents, `Total Entries: 1`, "Test: "+test.desc)

		// Simulate .Critical()
		contents, err = marshalEmail(cfg, test.msg, false)
		if err != nil {
			t.Fatal(err)
		}

		if testing.Verbose() {
			t.Logf("Critical:\n%s", contents)
		}

		require.Contains(t, contents, test.failureLine, "Test: "+test.desc)
		require.Contains(t, contents, "Moov")
		require.Contains(t, contents, `Debits:  $105.00`, "Test: "+test.desc)
		require.Contains(t, contents, `Credits: $0.00`, "Test: "+test.desc)
		require.Contains(t, contents, `Batches: 1`, "Test: "+test.desc)
		require.Contains(t, contents, `Total Entries: 1`, "Test: "+test.desc)
	}
}

func TestMarshal__IATEntries(t *testing.T) {
	file, err := ach.ReadFile(filepath.Join("..", "incoming", "odfi", "testdata", "iat-credit.ach"))
	require.NoError(t, err)
	require.Empty(t, file.Batches)
	require.Len(t, file.IATBatches, 1)

	msg := &Message{
		Direction: Upload,
		File:      file,
		Filename:  "iat-credit.ach",
		Hostname:  "ftp.bank.com:3294",
	}

	t.Run("email", func(t *testing.T) {
		contents, err := marshalEmail(&service.Email{CompanyName: "Moov"}, msg, true)
		require.NoError(t, err)
		require.Contains(t, contents, "Credits: $1,000.00")
		require.Contains(t, contents, "Batches: 1")
		require.Contains(t, contents, "Total Entries: 1")
	})

	t.Run("slack", func(t *testing.T) {
		contents := marshalSlackMessage(success, msg)
		require.Contains(t, contents, "1 Entries | Debits: 0.00 | Credits: 1,000.00")
	})

	t.Run("kafka", func(t *testing.T) {
		evt := marshalKafkaMessage(success, msg)
		require.Equal(t, 1, evt.Entries)
		require.Equal(t, "1,000.00", evt.CreditTotal)
	})

	t.Run("mixed with other batches", func(t *testing.T) {
		mixed, err := ach.ReadFile(filepath.Join("..", "..", "testdata", "ppd-debit.ach"))
		require.NoError(t, err)
		require.Equal(t, 1, countEntries(mixed))

		mixed.IATBatches = file.IATBatches
		require.Equal(t, 2, countEntries(mixed))
	})
}
