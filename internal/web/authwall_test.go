package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MathiasDPX/archivetube/internal/config"
	"github.com/MathiasDPX/archivetube/internal/domain"
)

func testHandlers(cfg *config.Config) *handlers {
	return &handlers{config: cfg}
}

func TestPublicMediaPath(t *testing.T) {
	public := []string{
		"/data/media/channels/UC123/abc123/video.webp",
		"/data/media/channels/UC123/avatar.jpg",
		"/data/media/channels/UC123/banner.png",
		"media/channels/UC123/video.JPG",
	}
	for _, p := range public {
		if !publicMediaPath(p) {
			t.Errorf("expected public: %s", p)
		}
	}
	protected := []string{
		"/data/media/channels/UC123/abc123/video.mp4",
		"/data/media/channels/UC123/abc123/audio.en.m4a",
		"/data/media/channels/UC123/abc123/video.en.vtt",
		"/data/media/channels/UC123/abc123/video.info.json",
		"/data/media/channels/UC123/abc123/video.mkv",
	}
	for _, p := range protected {
		if publicMediaPath(p) {
			t.Errorf("expected protected: %s", p)
		}
	}
}

func TestWatchProtected(t *testing.T) {
	h := testHandlers(&config.Config{})
	h.config.Auth.RequireAuthForWatch = true
	h.config.Auth.Mode = "none"
	if h.watchProtected() {
		t.Error("mode=none should not be protected (nobody can log in)")
	}
	h.config.Auth.Mode = "password"
	h.config.Auth.PasswordHash = "hash"
	if !h.watchProtected() {
		t.Error("password mode + flag should be protected")
	}
	h.config.Auth.RequireAuthForWatch = false
	if h.watchProtected() {
		t.Error("flag off should not be protected")
	}
}

func TestRequireAuthForMedia(t *testing.T) {
	cfg := &config.Config{}
	cfg.Auth.RequireAuthForWatch = true
	cfg.Auth.Mode = "password"
	cfg.Auth.PasswordHash = "hash"
	cfg.API = map[string]*config.APIClientConfig{
		"bot": {Key: "secret123"},
	}
	h := testHandlers(cfg)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	wall := h.requireAuthForMedia(next)

	// public thumbnail stays open anonymously
	req := httptest.NewRequest("GET", "/data/media/channels/UC/a/video.webp", nil)
	rec := httptest.NewRecorder()
	wall.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("thumbnail should be public, got %d", rec.Code)
	}

	// video file blocked anonymously
	req = httptest.NewRequest("GET", "/data/media/channels/UC/a/video.mp4", nil)
	rec = httptest.NewRecorder()
	wall.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("video should be 401 anonymously, got %d", rec.Code)
	}

	// video file allowed with API key
	req = httptest.NewRequest("GET", "/data/media/channels/UC/a/video.mp4", nil)
	req.Header.Set("Authorization", "Bearer secret123")
	rec = httptest.NewRecorder()
	wall.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("video should be 200 with API key, got %d", rec.Code)
	}
}

func TestWatchLocked(t *testing.T) {
	cfg := &config.Config{}
	cfg.Auth.RequireAuthForWatch = true
	cfg.Auth.Mode = "password"
	cfg.Auth.PasswordHash = "hash"
	h := testHandlers(cfg)

	// anonymous -> locked, page stays public
	req := httptest.NewRequest("GET", "/videos/abc123", nil)
	if !h.watchLocked(req) {
		t.Error("anonymous request should render locked player")
	}

	// wall disabled -> never locked
	cfg2 := &config.Config{}
	h2 := testHandlers(cfg2)
	if h2.watchLocked(req) {
		t.Error("wall disabled should never lock")
	}
}

func TestVideoTemplateLockedRender(t *testing.T) {
	tmpl, err := NewTemplates("../../web/templates")
	if err != nil {
		t.Fatalf("parsing templates: %v", err)
	}
	data := func(locked bool) VideoData {
		return VideoData{
			Video: &domain.Video{
				YoutubeVideoID:   "abc123",
				Title:            "Test video",
				Description:      "A description",
				VideoRelPath:     "media/channels/UC/a/video.mp4",
				ThumbnailRelPath: "media/channels/UC/a/video.webp",
			},
			Channel: &domain.Channel{
				YoutubeChannelID: "UC",
				Name:             "Creator",
				ThumbnailPath:    "media/channels/UC/avatar.jpg",
			},
			Locked: locked,
		}
	}

	// locked: sign-in prompt, no stream URLs, but metadata + thumbnail stay
	rec := httptest.NewRecorder()
	if err := tmpl.render(rec, "video.tmpl", data(true), false, true, "http://x/videos/abc123"); err != nil {
		t.Fatalf("render locked: %v", err)
	}
	out := rec.Body.String()
	if !strings.Contains(out, "Sign in to watch") {
		t.Error("locked page should show sign-in prompt")
	}
	if strings.Contains(out, "video.mp4") {
		t.Error("locked page must not leak the video file URL")
	}
	if strings.Contains(out, "video-player") {
		t.Error("locked page must not render the video element")
	}
	if !strings.Contains(out, "Test video") || !strings.Contains(out, "Creator") {
		t.Error("locked page should keep title and creator infos")
	}

	// unlocked: playable player with stream URL
	rec = httptest.NewRecorder()
	if err := tmpl.render(rec, "video.tmpl", data(false), true, true, "http://x/videos/abc123"); err != nil {
		t.Fatalf("render unlocked: %v", err)
	}
	out = rec.Body.String()
	if !strings.Contains(out, "video-player") || !strings.Contains(out, "video.mp4") {
		t.Error("unlocked page should render the playable video element")
	}
}
