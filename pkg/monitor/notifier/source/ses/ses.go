package ses

import (
	"context"
	"errors"
	"fmt"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/aws/aws-sdk-go-v2/service/ses/types"
	"github.com/aws/smithy-go"
	"github.com/sirupsen/logrus"

	"github.com/ethpandaops/splitoor/pkg/monitor/event"
)

const SourceType = "ses"

type SES struct {
	log     logrus.FieldLogger
	monitor string
	name    string
	config  *Config
	client  *ses.Client
	metrics *Metrics

	includeMonitorName bool
	includeGroupName   bool
	docs               *string
}

func NewSES(ctx context.Context, log logrus.FieldLogger, monitor, name string, docs *string, includeMonitorName, includeGroupName bool, config *Config) (*SES, error) {
	if config == nil {
		return nil, errors.New("config is required")
	}

	// Credentials and region come from the environment (AWS_ACCESS_KEY_ID,
	// AWS_REGION, ...), shared config or the workload's role.
	awsConfig, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	return &SES{
		log:                log.WithField("source", "ses"),
		monitor:            monitor,
		name:               name,
		config:             config,
		client:             ses.NewFromConfig(awsConfig),
		metrics:            GetMetricsInstance("splitoor_notifier_ses", monitor),
		includeMonitorName: includeMonitorName,
		includeGroupName:   includeGroupName,
		docs:               docs,
	}, nil
}

func (s *SES) Start(ctx context.Context) error {
	return nil
}

func (s *SES) Stop(ctx context.Context) error {
	return nil
}

func (s *SES) GetType() string {
	return SourceType
}

func (s *SES) GetName() string {
	return s.name
}

func (s *SES) GetConfig() *Config {
	return s.config
}

func (s *SES) Publish(ctx context.Context, e event.Event) error {
	var errorType string

	defer func() {
		if errorType != "" {
			s.metrics.IncErrors(s.monitor, s.name, s.GetType(), errorType)
		} else {
			s.metrics.IncMessagesPublished(s.monitor, s.name, s.GetType())
		}
	}()

	description := e.GetDescriptionText(s.includeMonitorName, s.includeGroupName)

	if s.docs != nil {
		docURL := strings.ReplaceAll(*s.docs, ":group", e.GetGroup())
		description = fmt.Sprintf("%s\n\nGo to docs: %s", description, docURL)
	}

	input := &ses.SendEmailInput{
		Destination: &types.Destination{
			ToAddresses: s.config.To,
		},
		Message: &types.Message{
			Body: &types.Body{
				Text: &types.Content{
					Charset: new("UTF-8"),
					Data:    new(description),
				},
			},
			Subject: &types.Content{
				Charset: new("UTF-8"),
				Data:    new("🚨 " + e.GetTitle(s.includeMonitorName, s.includeGroupName)),
			},
		},
		Source: new(s.config.From),
	}

	_, err := s.client.SendEmail(ctx, input)
	if err != nil {
		switch {
		case isAPIError[*types.MessageRejected](err):
			errorType = "message_rejected"

			return fmt.Errorf("message rejected: %w", err)
		case isAPIError[*types.MailFromDomainNotVerifiedException](err):
			errorType = "domain_not_verified"

			return fmt.Errorf("mail from domain not verified: %w", err)
		case isAPIError[*types.ConfigurationSetDoesNotExistException](err):
			errorType = "config_set_not_found"

			return fmt.Errorf("configuration set does not exist: %w", err)
		case isAPIError[smithy.APIError](err):
			errorType = "unknown_aws_error"

			return fmt.Errorf("aws error: %w", err)
		}

		errorType = "send_error"

		return fmt.Errorf("failed to send email: %w", err)
	}

	return nil
}

// isAPIError reports whether err wraps an error of type E.
func isAPIError[E error](err error) bool {
	_, ok := errors.AsType[E](err)

	return ok
}
