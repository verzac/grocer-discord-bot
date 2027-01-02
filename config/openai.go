package config

import (
	"os"
	"strings"
)

// DefaultOpenAIModel is used when OPENAI_MODEL is unset.
const DefaultOpenAIModel = "gpt-5.4-mini"

func GetOpenAIAPIKey() string {
	return strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
}

func GetOpenAIModel() string {
	if m := strings.TrimSpace(os.Getenv("OPENAI_MODEL")); m != "" {
		return m
	}
	return DefaultOpenAIModel
}

func IsOpenAIEnabled() bool {
	return GetOpenAIAPIKey() != ""
}
