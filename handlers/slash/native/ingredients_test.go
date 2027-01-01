package native

import (
	"fmt"
	"strings"
	"testing"
)

func TestFormatIngredientsFollowupBodyIncludesExperimentalNotice(t *testing.T) {
	body := formatIngredientsFollowupBody([]string{"2 eggs", "1 cup flour"})
	if !strings.Contains(body, "1. 2 eggs\n2. 1 cup flour") {
		t.Fatalf("expected numbered items, got:\n%s", body)
	}
	if !strings.HasSuffix(body, "-# `/ingredients` is experimental, so the list may be incomplete or wrong. Please double-check it before adding.") {
		t.Fatalf("expected experimental notice at the end, got:\n%s", body)
	}
}

func TestFormatIngredientsFollowupBodyTruncatedKeepsNoticeWithinDiscordLimit(t *testing.T) {
	items := make([]string, 200)
	for i := range items {
		items[i] = fmt.Sprintf("ingredient number %d with a fairly long name", i)
	}
	body := formatIngredientsFollowupBody(items)
	// Discord's message content limit.
	if len(body) > 2000 {
		t.Fatalf("body length %d exceeds 2000", len(body))
	}
	if !strings.Contains(body, "other grocery items") {
		t.Fatalf("expected truncation marker, got:\n%s", body)
	}
	if !strings.Contains(body, "is experimental") {
		t.Fatalf("expected experimental notice, got:\n%s", body)
	}
}
