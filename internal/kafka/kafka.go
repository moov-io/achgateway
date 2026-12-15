package kafka

import (
	"context"
	"crypto/tls"
	"time"

	"github.com/moov-io/achgateway/internal/service"
	"github.com/moov-io/base/log"

	"github.com/IBM/sarama"
	"github.com/aws/aws-msk-iam-sasl-signer-go/signer"
	"gocloud.dev/pubsub"
	"gocloud.dev/pubsub/kafkapubsub"
)

// These variables let tests replace the functions that connect to Kafka.
var (
	openKafkaTopic        = kafkapubsub.OpenTopic
	openKafkaSubscription = kafkapubsub.OpenSubscription
)

type MSKAccessTokenProvider struct {
	Region      string
	Profile     string
	RoleARN     string
	SessionName string
}

func (m *MSKAccessTokenProvider) Token() (*sarama.AccessToken, error) {
	var token string
	var err error

	// Choose the correct AWS authentication method
	switch {
	case m.Profile != "":
		token, _, err = signer.GenerateAuthTokenFromProfile(context.TODO(), m.Region, m.Profile)
	case m.RoleARN != "":
		token, _, err = signer.GenerateAuthTokenFromRole(context.TODO(), m.Region, m.RoleARN, m.SessionName)
	default:
		token, _, err = signer.GenerateAuthToken(context.TODO(), m.Region)
	}

	if err != nil {
		return nil, err
	}
	return &sarama.AccessToken{Token: token}, nil
}

// OpenTopic opens the topic and gives up after a connect timeout.
// Use it while the service starts, so a missing broker stops the process.
func OpenTopic(logger log.Logger, cfg *service.KafkaConfig) (*pubsub.Topic, error) {
	return openTopic(logger, cfg, connectTimeout)
}

// OpenTopicNoTimeout opens the topic without a connect timeout.
// Use it for a running service, such as the notifications after an upload.
func OpenTopicNoTimeout(logger log.Logger, cfg *service.KafkaConfig) (*pubsub.Topic, error) {
	return openTopic(logger, cfg, 0)
}

func openTopic(logger log.Logger, cfg *service.KafkaConfig, timeout time.Duration) (*pubsub.Topic, error) {
	config := kafkapubsub.MinimalConfig()
	config.Net.TLS.Enable = cfg.TLS
	config.Version = sarama.V2_8_2_0
	config.Net.SASL.Enable = cfg.Key != ""

	switch cfg.SASLMechanism {
	case "AWS_MSK_IAM":
		if cfg.Provider != nil && cfg.Provider.AWS != nil {
			config.Net.SASL.TokenProvider = &MSKAccessTokenProvider{
				Region:      cfg.Provider.AWS.Region,
				Profile:     cfg.Provider.AWS.Profile,
				RoleARN:     cfg.Provider.AWS.RoleARN,
				SessionName: cfg.Provider.AWS.SessionName,
			}
		}
		config.Net.SASL.Mechanism = sarama.SASLTypeOAuth
		config.Net.TLS.Enable = true
		config.Net.TLS.Config = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}

	default:
		config.Net.SASL.Mechanism = sarama.SASLTypePlaintext
	}

	config.Net.SASL.User = cfg.Key
	config.Net.SASL.Password = cfg.Secret

	if cfg.Producer.MaxMessageBytes > 0 {
		config.Producer.MaxMessageBytes = cfg.Producer.MaxMessageBytes
	}

	logger.Info().
		Set("tls", log.Bool(cfg.TLS)).
		Set("group", log.String(cfg.Group)).
		Set("sasl.enable", log.Bool(config.Net.SASL.Enable)).
		Set("sasl.mechanism", log.String(string(config.Net.SASL.Mechanism))).
		Set("sasl.user", log.String(cfg.Key)).
		Set("topic", log.String(cfg.Topic)).
		Log("opening kafka topic")

	// Read the variable here, so the goroutine in openWithTimeout does not read it later.
	open := openKafkaTopic
	return openWithTimeout("topic "+cfg.Topic, cfg.Brokers, timeout,
		func() (*pubsub.Topic, error) {
			return open(cfg.Brokers, config, cfg.Topic, nil)
		},
		func(topic *pubsub.Topic) { _ = topic.Shutdown(context.Background()) },
	)
}

// OpenSubscription opens the subscription and gives up after a connect timeout.
// Use it while the service starts, so a missing broker stops the process.
func OpenSubscription(logger log.Logger, cfg *service.KafkaConfig) (*pubsub.Subscription, error) {
	return openSubscription(logger, cfg, connectTimeout)
}

// ReopenSubscription opens the subscription without a connect timeout.
// Use it to recover a subscription of a running service.
func ReopenSubscription(logger log.Logger, cfg *service.KafkaConfig) (*pubsub.Subscription, error) {
	return openSubscription(logger, cfg, 0)
}

func openSubscription(logger log.Logger, cfg *service.KafkaConfig, timeout time.Duration) (*pubsub.Subscription, error) {
	config := kafkapubsub.MinimalConfig()
	config.Net.TLS.Enable = cfg.TLS
	config.Version = sarama.V2_8_2_0
	config.Net.SASL.Enable = cfg.Key != ""
	// Default to PLAIN if no SASL mechanism is specified
	switch cfg.SASLMechanism {
	case "AWS_MSK_IAM":
		if cfg.Provider != nil && cfg.Provider.AWS != nil {
			config.Net.SASL.TokenProvider = &MSKAccessTokenProvider{
				Region:      cfg.Provider.AWS.Region,
				Profile:     cfg.Provider.AWS.Profile,
				RoleARN:     cfg.Provider.AWS.RoleARN,
				SessionName: cfg.Provider.AWS.SessionName,
			}
		}
		config.Net.SASL.Mechanism = sarama.SASLTypeOAuth
		config.Net.TLS.Enable = true
		config.Net.TLS.Config = &tls.Config{
			MinVersion: tls.VersionTLS12,
		}

	default:
		config.Net.SASL.Mechanism = sarama.SASLTypePlaintext
	}

	config.Net.SASL.User = cfg.Key
	config.Net.SASL.Password = cfg.Secret

	// AutoCommit in Sarama refers to "automated publishing of consumer offsets
	// to the broker" rather than a Kafka broker's meaning of "commit consumer
	// offsets on read" which leads to "at-most-once" delivery.
	config.Consumer.Offsets.AutoCommit.Enable = cfg.AutoCommit

	config.Consumer.Offsets.Initial = sarama.OffsetNewest
	config.Consumer.IsolationLevel = sarama.ReadCommitted

	logger.Info().
		Set("tls", log.Bool(cfg.TLS)).
		Set("group", log.String(cfg.Group)).
		Set("sasl.enable", log.Bool(config.Net.SASL.Enable)).
		Set("sasl.mechanism", log.String(string(config.Net.SASL.Mechanism))).
		Set("sasl.user", log.String(cfg.Key)).
		Set("topic", log.String(cfg.Topic)).
		Log("setting up kafka subscription")

	// Read the variable here, so the goroutine in openWithTimeout does not read it later.
	open := openKafkaSubscription
	return openWithTimeout("subscription "+cfg.Topic, cfg.Brokers, timeout,
		func() (*pubsub.Subscription, error) {
			return open(cfg.Brokers, config, cfg.Group, []string{cfg.Topic}, &kafkapubsub.SubscriptionOptions{
				WaitForJoin: 10 * time.Second,
			})
		},
		func(sub *pubsub.Subscription) { _ = sub.Shutdown(context.Background()) },
	)
}
