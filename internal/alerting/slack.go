package alerting

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/slack-go/slack"
)

type Slack struct {
	accessToken string
	channelID   string
	webhookURL  string
	client      *slack.Client
}

func NewSlackAlerter(cfg *service.SlackAlerting) (*Slack, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.WebhookURL != "" {
		return &Slack{webhookURL: strings.TrimSpace(cfg.WebhookURL)}, nil
	}
	notifier := &Slack{
		accessToken: cfg.AccessToken,
		channelID:   cfg.ChannelID,
		client:      slack.New(cfg.AccessToken),
	}
	if err := notifier.AuthTest(); err != nil {
		return nil, err
	}
	return notifier, nil
}

func (s *Slack) AlertError(e error) error {
	if e == nil {
		return nil
	}

	if s.webhookURL != "" {
		err := slack.PostWebhookContext(context.Background(), s.webhookURL, &slack.WebhookMessage{
			Text: fmt.Sprintf("%v", e),
		})
		if err != nil {
			return fmt.Errorf("sending slack webhook message: %v", err)
		}
		return nil
	}

	_, _, err := s.client.PostMessage(
		s.channelID,
		slack.MsgOptionText(fmt.Sprintf("%v", e), false),
		slack.MsgOptionAsUser(false),
	)
	if err != nil {
		return fmt.Errorf("sending slack message: %v", err)
	}

	return nil
}

func (s *Slack) AuthTest() error {
	if s == nil || s.client == nil {
		return errors.New("slack: nil or no slack client")
	}

	// make a call and verify we don't error
	resp, err := s.client.AuthTest()
	if err != nil {
		return fmt.Errorf("slack auth test: %v", err)
	}
	if resp.UserID == "" {
		return errors.New("slack: missing user_id")
	}

	return nil
}
