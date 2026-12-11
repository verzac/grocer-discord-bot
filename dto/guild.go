package dto

type UserGuild struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
	// Permissions is the user's permission bitfield in the guild, as reported by Discord. Not serialized.
	Permissions int64 `json:"-"`
}

type UserGuildsResponse struct {
	Guilds []UserGuild `json:"guilds"`
}
