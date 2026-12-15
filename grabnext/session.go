package grabnext

import (
	"math"

	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/events"
)

// Event names that Silo hosts sent before the SDK's event catalog. Current
// hosts send session.* instead; older ones still need these.
const (
	legacySessionsChanged  = "playback_sessions_changed"
	legacySessionsReplaced = "sessions.replaced"
)

// Session follows Silo's native /api/v2/admin/sessions response. Identity
// filters can name either an account or a household profile.
type Session struct {
	SessionID       string  `json:"session_id"`
	MediaType       string  `json:"media_type"`
	SeriesName      string  `json:"series_name"`
	SeasonNumber    *int    `json:"season_number"`
	EpisodeNumber   *int    `json:"episode_number"`
	UserID          string  `json:"user_id"`
	Username        string  `json:"username"`
	ProfileID       string  `json:"profile_id"`
	ProfileName     string  `json:"profile_name"`
	IsPaused        bool    `json:"is_paused"`
	PositionSeconds float64 `json:"position_seconds"`
	FileDuration    *int    `json:"file_duration"`
}

// Silo reports position and file duration in seconds. This is playback
// progress, including resumed/seeked positions, rather than elapsed watch time.
func (s Session) reachedProgress(percent int) bool {
	if percent == 0 {
		return true
	}
	if s.FileDuration == nil || *s.FileDuration <= 0 || s.PositionSeconds < 0 || math.IsNaN(s.PositionSeconds) || math.IsInf(s.PositionSeconds, 0) {
		return false
	}
	return s.PositionSeconds/float64(*s.FileDuration)*100 >= float64(percent)
}

// sessionFromHistory turns a session.stopped history entry into a Session at
// its final position. A completed entry counts as fully watched; otherwise
// progress is the time watched over the episode's duration.
func sessionFromHistory(h *events.PlaybackHistoryEntry) (Session, bool) {
	if h == nil {
		return Session{}, false
	}
	session := Session{
		SessionID: h.SessionID, MediaType: h.MediaType, SeriesName: h.SeriesTitle,
		SeasonNumber: h.SeasonNumber, EpisodeNumber: h.EpisodeNumber,
		UserID: h.UserID, Username: h.Username, ProfileID: h.ProfileID, ProfileName: h.ProfileName,
		PositionSeconds: h.WatchedSeconds,
	}
	if h.DurationSeconds != nil && *h.DurationSeconds > 0 && !math.IsInf(*h.DurationSeconds, 0) {
		duration := max(1, int(math.Round(*h.DurationSeconds)))
		session.FileDuration = &duration
	}
	if h.Completed {
		if session.FileDuration == nil {
			one := 1
			session.FileDuration = &one
		}
		session.PositionSeconds = float64(*session.FileDuration)
	}
	return session, true
}
