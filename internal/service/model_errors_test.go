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
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSlackAlerting_Validate(t *testing.T) {
	cases := map[string]struct {
		cfg     SlackAlerting
		wantErr string
	}{
		"access token":       {cfg: SlackAlerting{AccessToken: "xoxb", ChannelID: "C1"}},
		"webhook":            {cfg: SlackAlerting{WebhookURL: "https://hooks.slack.com/x"}},
		"empty":              {cfg: SlackAlerting{}, wantErr: "access token or webhook url is missing"},
		"whitespace webhook": {cfg: SlackAlerting{WebhookURL: "   "}, wantErr: "access token or webhook url is missing"},
		"channel only":       {cfg: SlackAlerting{ChannelID: "C1"}, wantErr: "access token or webhook url is missing"},
		"webhook and token":  {cfg: SlackAlerting{WebhookURL: "u", AccessToken: "xoxb"}, wantErr: "cannot be combined"},
		"webhook and chan":   {cfg: SlackAlerting{WebhookURL: "u", ChannelID: "C1"}, wantErr: "cannot be combined"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestErrorAlerting_Validate__Slack(t *testing.T) {
	require.NoError(t, ErrorAlerting{}.Validate())
	require.NoError(t, ErrorAlerting{Slack: &SlackAlerting{WebhookURL: "u"}}.Validate())
	require.Error(t, ErrorAlerting{Slack: &SlackAlerting{}}.Validate())
}
