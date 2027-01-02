package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	openaisdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
)

const (
	defaultTimeout    = 60 * time.Second
	defaultMaxRetries = 1
)

type sdkClient struct {
	client  openaisdk.Client
	model   string
	timeout time.Duration
}

// NewClient returns a Client that calls the OpenAI Responses API. opts are appended
// after the defaults, so tests can override the base URL or retries.
func NewClient(apiKey, model string, opts ...option.RequestOption) Client {
	allOpts := append([]option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithMaxRetries(defaultMaxRetries),
	}, opts...)
	return &sdkClient{
		client:  openaisdk.NewClient(allOpts...),
		model:   model,
		timeout: defaultTimeout,
	}
}

func (c *sdkClient) Configured() bool { return true }

func (c *sdkClient) CreateStructured(ctx context.Context, req StructuredRequest, out any) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	params := responses.ResponseNewParams{
		Model: c.model,
		Input: responses.ResponseNewParamsInputUnion{
			OfString: openaisdk.String(req.Input),
		},
		// Entries are user data; do not keep them on OpenAI's side beyond the request.
		Store: openaisdk.Bool(false),
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name:   req.SchemaName,
					Schema: req.Schema,
					Strict: openaisdk.Bool(true),
				},
			},
		},
	}
	if req.Instructions != "" {
		params.Instructions = openaisdk.String(req.Instructions)
	}
	if req.MaxOutputTokens > 0 {
		params.MaxOutputTokens = openaisdk.Int(req.MaxOutputTokens)
	}

	res, err := c.client.Responses.New(ctx, params)
	if err != nil {
		return fmt.Errorf("openai request failed: %w", err)
	}
	text, err := finalOutputText(res)
	if err != nil {
		return err
	}
	return decodeOutput(text, out)
}

func finalOutputText(res *responses.Response) (string, error) {
	if res.Status == responses.ResponseStatusIncomplete {
		return "", fmt.Errorf("%w: %s", ErrIncomplete, res.IncompleteDetails.Reason)
	}
	if res.Status != responses.ResponseStatusCompleted {
		return "", fmt.Errorf("%w: response status %q", ErrInvalidOutput, res.Status)
	}
	var text *string
	for _, item := range res.Output {
		if item.Type != "message" || (item.Phase != "" && item.Phase != responses.ResponseOutputMessagePhaseFinalAnswer) {
			continue
		}
		if item.Status != "completed" {
			return "", fmt.Errorf("%w: output message status %q", ErrIncomplete, item.Status)
		}
		for _, part := range item.Content {
			switch part.Type {
			case "refusal":
				return "", fmt.Errorf("%w: %s", ErrRefused, part.Refusal)
			case "output_text":
				if text != nil {
					return "", fmt.Errorf("%w: more than one output text part", ErrInvalidOutput)
				}
				t := part.Text
				text = &t
			}
		}
	}
	if text == nil {
		return "", fmt.Errorf("%w: no output text", ErrInvalidOutput)
	}
	return *text, nil
}

func decodeOutput(text string, out any) error {
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidOutput, err)
	}
	return nil
}
