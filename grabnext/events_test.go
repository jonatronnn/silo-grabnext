package grabnext

import (
	"context"
	"strings"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/events"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimehost"
	"google.golang.org/protobuf/types/known/structpb"
)

func stoppedEvent(t *testing.T, id string, watched, duration float64, completed bool) *pluginv1.HandleEventRequest {
	t.Helper()
	history := map[string]any{
		"session_id": id, "user_id": "10", "username": "Account", "profile_id": "profile-1", "profile_name": "Viewer",
		"media_type": "episode", "series_title": "Example", "season_number": 1, "episode_number": 8,
		"watched_seconds": watched, "duration_seconds": duration, "completed": completed,
	}
	payload, err := structpb.NewStruct(map[string]any{"session_id": id, "seq": 3, "state": "stopped", "history": history})
	if err != nil {
		t.Fatal(err)
	}
	return &pluginv1.HandleEventRequest{EventName: events.SessionStopped, EventId: id, Payload: payload}
}

// A stopped event carries the finished episode, so it triggers without
// polling Silo: the host URL is never discovered here.
func TestStoppedEventTriggersWithoutPollingSilo(t *testing.T) {
	f := newSonarr(t)
	s := NewServer(nil)
	configure(t, s, Config{Enabled: true, TriggerEpisodes: 1, MinWatchedPercent: 90, SiloAPIKey: "silo-secret", SonarrURL: f.server.URL + "/sonarr", SonarrAPIKey: "sonarr-secret"})
	s.hostInfo = func(context.Context) (*runtimehost.HostInfo, error) {
		t.Fatal("stopped event polled Silo")
		return nil, nil
	}
	if _, err := s.HandleEvent(context.Background(), stoppedEvent(t, "s-below", 850, 1000, false)); err != nil || f.mutated() {
		t.Fatalf("below-threshold stop changed Sonarr: %v", err)
	}
	if _, err := s.HandleEvent(context.Background(), stoppedEvent(t, "s-done", 920, 1000, false)); err != nil {
		t.Fatal(err)
	}
	if len(f.commands) != 1 || f.commands[0].Name != "SeasonSearch" {
		t.Fatalf("threshold stop did not search: %+v", f.commands)
	}
}

func TestCompletedStopCountsAsFullyWatched(t *testing.T) {
	f := newSonarr(t)
	s := NewServer(nil)
	configure(t, s, Config{Enabled: true, TriggerEpisodes: 1, MinWatchedPercent: 100, SiloAPIKey: "silo-secret", SonarrURL: f.server.URL + "/sonarr", SonarrAPIKey: "sonarr-secret"})
	// Resumed playback: little watch time this session, but Silo marked it completed.
	if _, err := s.HandleEvent(context.Background(), stoppedEvent(t, "s-resumed", 120, 1000, true)); err != nil {
		t.Fatal(err)
	}
	if len(f.commands) != 1 {
		t.Fatalf("completed stop did not search: %+v", f.commands)
	}
}

func TestMalformedOrEmptyStoppedEventIsIgnored(t *testing.T) {
	s := NewServer(nil)
	configure(t, s, Config{Enabled: true, TriggerEpisodes: 1, SiloAPIKey: "k", SonarrURL: "http://127.0.0.1:1", SonarrAPIKey: "k"})
	for _, req := range []*pluginv1.HandleEventRequest{
		{EventName: events.SessionStopped},
		{EventName: events.SessionStopped, Payload: &structpb.Struct{Fields: map[string]*structpb.Value{"seq": structpb.NewStringValue("x")}}},
	} {
		if _, err := s.HandleEvent(context.Background(), req); err != nil {
			t.Fatalf("malformed event must be dropped, not retried: %v", err)
		}
	}
}

func TestSessionStateEventsPollSilo(t *testing.T) {
	for _, name := range []string{events.SessionStarted, events.SessionPaused, events.SessionResumed} {
		t.Run(name, func(t *testing.T) {
			f := newSonarr(t)
			session := playing()
			session.FileDuration, session.PositionSeconds = ptr(1000), 950
			host := silo(t, []Session{session})
			s := NewServer(nil)
			configure(t, s, Config{Enabled: true, TriggerEpisodes: 1, MinWatchedPercent: 90, SiloURL: host.URL + "/silo", SiloAPIKey: "silo-secret", SonarrURL: f.server.URL + "/sonarr", SonarrAPIKey: "sonarr-secret"})
			if _, err := s.HandleEvent(context.Background(), &pluginv1.HandleEventRequest{EventName: name}); err != nil {
				t.Fatal(err)
			}
			if len(f.commands) != 1 {
				t.Fatalf("%s did not process live sessions", name)
			}
		})
	}
}

func TestSettingsCheckUsesStagedConfig(t *testing.T) {
	f := newSonarr(t)
	host := silo(t, []Session{})
	s := NewServer(nil)
	s.hostInfo = func(context.Context) (*runtimehost.HostInfo, error) {
		return &runtimehost.HostInfo{InternalBaseURL: host.URL + "/silo"}, nil
	}
	staged := func(sonarrURL, sonarrKey string) *pluginv1.TestConfigurationRequest {
		v, err := structpb.NewStruct(map[string]any{"silo_api_key": "silo-secret", "sonarr_url": sonarrURL, "sonarr_api_key": sonarrKey})
		if err != nil {
			t.Fatal(err)
		}
		return &pluginv1.TestConfigurationRequest{Config: []*pluginv1.ConfigEntry{{Key: ConfigKey, Value: v}}}
	}
	ok, err := s.TestConfiguration(context.Background(), staged(f.server.URL+"/sonarr", "sonarr-secret"))
	if err != nil || !ok.GetOk() {
		t.Fatalf("working settings failed: %v %q", err, ok.GetMessage())
	}
	bad, err := s.TestConfiguration(context.Background(), staged("http://127.0.0.1:1/sonarr", "other-key"))
	if err != nil || bad.GetOk() || bad.GetMessage() == "" {
		t.Fatalf("unreachable Sonarr passed: %v %+v", err, bad)
	}
	for _, secret := range []string{"silo-secret", "other-key"} {
		if contains(bad.GetMessage(), secret) {
			t.Fatal("check message leaked a secret")
		}
	}
	if s.snapshot().SonarrAPIKey != "" || f.mutated() {
		t.Fatal("settings check changed running config or Sonarr")
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
