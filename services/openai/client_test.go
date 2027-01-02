package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type orderOut struct {
	Order []int `json:"order"`
}

var testSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"order": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
	},
	"required":             []string{"order"},
	"additionalProperties": false,
}

func testRequest() StructuredRequest {
	return StructuredRequest{
		SchemaName:      "order",
		Schema:          testSchema,
		Instructions:    "sort these",
		Input:           "0: milk\n1: bread",
		MaxOutputTokens: 500,
	}
}

func messageResponse(status string, content ...map[string]any) map[string]any {
	return map[string]any{
		"id":     "resp_1",
		"object": "response",
		"status": status,
		"model":  "test-model",
		"output": []any{
			map[string]any{
				"id":      "msg_1",
				"type":    "message",
				"role":    "assistant",
				"status":  "completed",
				"content": content,
			},
		},
	}
}

func outputText(text string) map[string]any {
	return map[string]any{"type": "output_text", "text": text, "annotations": []any{}}
}

func newTestClient(t *testing.T, handler http.HandlerFunc) Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return NewClient("test-key", "test-model", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func TestCreateStructuredSendsStrictSchemaAndDecodesOutput(t *testing.T) {
	var got map[string]any
	var gotAuth string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/responses", r.URL.Path)
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		require.NoError(t, json.Unmarshal(b, &got))
		writeJSON(w, 200, messageResponse("completed", outputText(`{"order":[1,0]}`)))
	})

	var out orderOut
	require.NoError(t, c.CreateStructured(context.Background(), testRequest(), &out))
	assert.Equal(t, []int{1, 0}, out.Order)

	assert.Equal(t, "Bearer test-key", gotAuth)
	assert.Equal(t, "test-model", got["model"])
	assert.Equal(t, "sort these", got["instructions"])
	assert.Equal(t, "0: milk\n1: bread", got["input"])
	assert.Equal(t, false, got["store"])
	assert.EqualValues(t, 500, got["max_output_tokens"])
	format := got["text"].(map[string]any)["format"].(map[string]any)
	assert.Equal(t, "json_schema", format["type"])
	assert.Equal(t, "order", format["name"])
	assert.Equal(t, true, format["strict"])
	assert.NotNil(t, format["schema"])
}

func TestCreateStructuredErrors(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    any
		wantErr error
	}{
		{
			name:    "incomplete at output limit",
			status:  200,
			body:    map[string]any{"id": "resp_1", "status": "incomplete", "incomplete_details": map[string]any{"reason": "max_output_tokens"}, "output": []any{}},
			wantErr: ErrIncomplete,
		},
		{
			name:    "refusal",
			status:  200,
			body:    messageResponse("completed", map[string]any{"type": "refusal", "refusal": "no"}),
			wantErr: ErrRefused,
		},
		{
			name:    "unparseable output",
			status:  200,
			body:    messageResponse("completed", outputText(`{"order":`)),
			wantErr: ErrInvalidOutput,
		},
		{
			name:    "no output text",
			status:  200,
			body:    map[string]any{"id": "resp_1", "status": "completed", "output": []any{}},
			wantErr: ErrInvalidOutput,
		},
		{
			name:    "failed status",
			status:  200,
			body:    map[string]any{"id": "resp_1", "status": "failed", "output": []any{}},
			wantErr: ErrInvalidOutput,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				writeJSON(w, tc.status, tc.body)
			})
			var out orderOut
			err := c.CreateStructured(context.Background(), testRequest(), &out)
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestCreateStructuredNon2xx(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, map[string]any{"error": map[string]any{"message": "boom", "type": "server_error"}})
	})
	var out orderOut
	err := c.CreateStructured(context.Background(), testRequest(), &out)
	require.Error(t, err)
	for _, sentinel := range []error{ErrNotConfigured, ErrIncomplete, ErrRefused, ErrInvalidOutput} {
		assert.False(t, errors.Is(err, sentinel))
	}
}

func TestCreateStructuredTimeout(t *testing.T) {
	release := make(chan struct{})
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	// Registered after the server's cleanup, so it runs first and lets Close return.
	t.Cleanup(func() { close(release) })
	c.(*sdkClient).timeout = 50 * time.Millisecond
	var out orderOut
	err := c.CreateStructured(context.Background(), testRequest(), &out)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestNotConfiguredClient(t *testing.T) {
	c := notConfiguredClient{}
	assert.False(t, c.Configured())
	var out orderOut
	assert.ErrorIs(t, c.CreateStructured(context.Background(), testRequest(), &out), ErrNotConfigured)
}

func TestFake(t *testing.T) {
	f := &Fake{Output: `{"order":[0,1]}`}
	var out orderOut
	require.NoError(t, f.CreateStructured(context.Background(), testRequest(), &out))
	assert.Equal(t, []int{0, 1}, out.Order)
	assert.Equal(t, 1, f.Calls())
	assert.Equal(t, "order", f.Requests[0].SchemaName)

	f = &Fake{Output: `not json`}
	assert.ErrorIs(t, f.CreateStructured(context.Background(), testRequest(), &out), ErrInvalidOutput)

	f = &Fake{NotConfigured: true}
	assert.False(t, f.Configured())
	assert.ErrorIs(t, f.CreateStructured(context.Background(), testRequest(), &out), ErrNotConfigured)
}
