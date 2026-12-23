package handlers

import "github.com/bwmarrin/discordgo"

// Async wraps a discordgo event handler so that it runs in its own goroutine. main.go sets Session.SyncEvents, so any
// handler that is slow or uses the session must be wrapped: otherwise it blocks the gateway, and a READY handler that
// uses the session can deadlock because Session.Open holds the session lock.
func Async[T any](handler func(*discordgo.Session, T)) func(*discordgo.Session, T) {
	return func(s *discordgo.Session, event T) {
		go handler(s, event)
	}
}
