package openai

import (
	"context"
	"sync"
)

// Fake is a Client for unit tests. It makes no network calls: it returns Err if set,
// otherwise it decodes Output into out the same way the real client decodes the model's text.
type Fake struct {
	NotConfigured bool
	Output        string
	Err           error
	// Handler, if set, is used instead of Output and Err.
	Handler func(ctx context.Context, req StructuredRequest) (string, error)

	mu       sync.Mutex
	Requests []StructuredRequest
}

func (f *Fake) Configured() bool { return !f.NotConfigured }

func (f *Fake) CreateStructured(ctx context.Context, req StructuredRequest, out any) error {
	f.mu.Lock()
	f.Requests = append(f.Requests, req)
	f.mu.Unlock()

	if f.NotConfigured {
		return ErrNotConfigured
	}
	text, err := f.Output, f.Err
	if f.Handler != nil {
		text, err = f.Handler(ctx, req)
	}
	if err != nil {
		return err
	}
	return decodeOutput(text, out)
}

// Calls returns how many times CreateStructured was called.
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Requests)
}
