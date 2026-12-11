package dto

// GuildConfigResponse is the guild configuration exposed by GET and PATCH /guild-config.
type GuildConfigResponse struct {
	AppIntentsEnabled bool `json:"app_intents_enabled"`
	UseEphemeral      bool `json:"use_ephemeral"`
	UseGrobulkReplace bool `json:"use_grobulk_replace"`
	// CanEdit is true when the caller may change the configuration (Administrator in the guild, Bearer auth only).
	CanEdit bool `json:"can_edit"`
}

// GuildConfigPatchRequest is the body of PATCH /guild-config.
type GuildConfigPatchRequest struct {
	AppIntentsEnabled *bool `json:"app_intents_enabled"`
}
