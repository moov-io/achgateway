package alerting

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/require"
)

func TestSlackErrorAlert(t *testing.T) {
	if os.Getenv("SLACK_ACCESS_TOKEN") == "" {
		t.Skip("Skip Slack notification as SLACK_ACCESS_TOKEN and SLACK_CHANNEL_ID are not set")
	}

	cfg := &service.SlackAlerting{
		AccessToken: os.Getenv("SLACK_ACCESS_TOKEN"),
		ChannelID:   os.Getenv("SLACK_CHANNEL_ID"),
	}

	notifier, err := NewSlackAlerter(cfg)
	require.NoError(t, err)
	require.NotNil(t, notifier)

	err = notifier.AlertError(errors.New("error message"))
	require.NoError(t, err)
}

func TestSlackWebhookAlert(t *testing.T) {
	var got slack.WebhookMessage
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&got))
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(svc.Close)

	notifier, err := NewSlackAlerter(&service.SlackAlerting{WebhookURL: " " + svc.URL + " "})
	require.NoError(t, err)

	require.NoError(t, notifier.AlertError(nil))
	require.Empty(t, got.Text)

	require.NoError(t, notifier.AlertError(errors.New("error message")))
	require.Equal(t, "error message", got.Text)
}

func TestSlackWebhookAlert__Error(t *testing.T) {
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(svc.Close)

	notifier, err := NewSlackAlerter(&service.SlackAlerting{WebhookURL: svc.URL})
	require.NoError(t, err)

	err = notifier.AlertError(errors.New("error message"))
	require.ErrorContains(t, err, "sending slack webhook message")
	require.NotContains(t, err.Error(), svc.URL)
}

func TestSlackAlerter__WhitespaceWebhook(t *testing.T) {
	notifier, err := NewSlackAlerter(&service.SlackAlerting{WebhookURL: "   "})
	require.ErrorContains(t, err, "access token or webhook url is missing")
	require.Nil(t, notifier)
}

func TestSlackAlerter__InvalidConfig(t *testing.T) {
	notifier, err := NewSlackAlerter(&service.SlackAlerting{})
	require.ErrorContains(t, err, "access token or webhook url is missing")
	require.Nil(t, notifier)
}

func TestNewAlerters__SlackWebhook(t *testing.T) {
	alerters, err := NewAlerters(service.ErrorAlerting{
		Slack: &service.SlackAlerting{WebhookURL: "http://localhost/hook"},
	})
	require.NoError(t, err)
	require.Len(t, alerters, 1)
	require.IsType(t, &Slack{}, alerters[0])
}
