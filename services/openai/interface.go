package openai

import (
	"context"
	"errors"

	"github.com/verzac/grocer-discord-bot/config"
	"go.uber.org/zap"
)

var (
	Service Client

	// ErrNotConfigured is returned when OPENAI_API_KEY is unset.
	ErrNotConfigured = errors.New("openai is not configured")
	// ErrIncomplete is returned when the model stopped early, e.g. at the output token limit.
	ErrIncomplete = errors.New("openai response is incomplete")
	// ErrRefused is returned when the model refused the request.
	ErrRefused = errors.New("openai refused the request")
	// ErrInvalidOutput is returned when the output is missing or does not decode into the target.
	ErrInvalidOutput = errors.New("openai output is invalid")
)

// StructuredRequest asks the model for a single JSON object that matches Schema.
type StructuredRequest struct {
	// SchemaName identifies the schema to OpenAI: letters, digits, '_' and '-', at most 64 characters.
	SchemaName   string
	Schema       map[string]any
	Instructions string
	Input        string
	// MaxOutputTokens caps the output, reasoning included. Zero leaves it to the model's default.
	MaxOutputTokens int64
}

type Client interface {
	// Configured reports whether calls can be made. When it is false, CreateStructured returns ErrNotConfigured.
	Configured() bool
	// CreateStructured sends req and JSON-decodes the model's output into out, which must be a pointer.
	CreateStructured(ctx context.Context, req StructuredRequest, out any) error
}

func Init(logger *zap.Logger) {
	if Service != nil {
		return
	}
	apiKey := config.GetOpenAIAPIKey()
	if apiKey == "" {
		logger.Info("OPENAI_API_KEY is not set; OpenAI features are disabled.")
		Service = notConfiguredClient{}
		return
	}
	Service = NewClient(apiKey, config.GetOpenAIModel())
}

type notConfiguredClient struct{}

func (notConfiguredClient) Configured() bool { return false }

func (notConfiguredClient) CreateStructured(context.Context, StructuredRequest, any) error {
	return ErrNotConfigured
}
