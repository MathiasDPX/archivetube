<div align="center">
<br>
  <img src="./web/static/logo.png" alt="ArchiveTube Logo" height="200"/>
  
  # ArchiveTube 
  
A self-hosted YouTube archiving application made for high-quality and complete archives

![Build workflow status badge](https://img.shields.io/github/actions/workflow/status/MathiasDPX/archivetube/publish-ghcr.yml) ![Last commit badge](https://img.shields.io/github/last-commit/MathiasDPX/archivetube)
</div>

## Features

- Authentication with password, oidc or none
- Optional authwall for watching/downloading videos (anti-scraping)
- Full video archiving (video, thumbnail, subtitles, description...)
- Dearrow integration
- Batch archiving of playlists or channels in one go
- YouTube-like interface
- rclone compatible, local file-based storage works with rclone mount 

## Installation

1. Create a `config.toml`

```toml
[server]
listen_addr = ":8080"

[auth]
mode = "password"
password_hash = "bcrypt-password"
```

### Protecting videos from scraping (authwall)

By default, archived videos can be watched and downloaded by anyone who can
reach the instance. To require authentication for watching and downloading
(while keeping browsing public), enable the watch authwall:

```toml
[auth]
mode = "password" # or "oidc"
password_hash = "bcrypt-password"
require_auth_for_watch = true
```

When enabled:
- `/videos/{id}` stays public (title, description, thumbnails, creator
  infos) but the player is locked behind a sign-in prompt — no video,
  audio or subtitle URLs are rendered for anonymous visitors
- video, audio and subtitle files under `/data/` require a logged-in session
  (or any valid API key); thumbnails and channel images stay public so
  browsing still works
- `/api/videos/{id}/download` returns `401` for anonymous callers

This requires an auth backend (`password` or `oidc`): with `mode = "none"`
there is nobody to log in as, so the wall stays open.

2. And that's all, now you can start ArchiveTube with Docker Compose

```yml
services:
  archivetube:
    container_name: archivetube
    image: ghcr.io/mathiasdpx/archivetube:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - ./data:/app/data
      - ./config.toml:/app/config.toml
```

You can find the full installation guide in the [documentation](https://mathiasdpx.github.io/archivetube/admin/installation.html)

# Development

Follow the 1st step of the normal installation for setting up the config and start 
