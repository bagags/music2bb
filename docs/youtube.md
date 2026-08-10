# YouTube output target

The CLI can search YouTube videos and write reviewed matches to a playlist. It
uses credentials from a Google Cloud project owned by the user; music2bb does
not ship a shared API key, OAuth client, or quota.

The native desktop GUI remains Bilibili-only. YouTube is available through the
CLI and the target-neutral Go API.

## Google Cloud setup

1. Create or select a Google Cloud project and enable **YouTube Data API v3**.
2. Create an API key for search. Restrict the key to YouTube Data API v3 and,
   where practical, add an application restriction.
3. Configure the OAuth consent screen. If the app is in testing, add every
   Google account that will use music2bb as a test user.
4. Create an OAuth client of type **Desktop app** and download its JSON file.
5. Set the credentials only in the environment where music2bb runs:

```bash
export MUSIC2BB_YOUTUBE_API_KEY='...'
export MUSIC2BB_YOUTUBE_OAUTH_CLIENT_FILE="$HOME/path/to/client_secret.json"
```

The API key is sufficient for search. Login, playlist listing, creation, and
playlist writes require the Desktop OAuth client. The client JSON is read at
startup and is not copied into the music2bb state directory.

## Login and commands

```bash
music2bb login --target youtube
music2bb collections list --target youtube
music2bb collections create 'Music' --target youtube --privacy private
music2bb collections create 'Share link' --target youtube --privacy unlisted
music2bb convert '<playlist-url>' --target youtube --collection 'Music' --yes
music2bb logout --target youtube
```

Login opens Google's authorization page in the system browser and also prints
the URL as a fallback. The callback binds a random `127.0.0.1` port, verifies a
cryptographic state value, and uses S256 PKCE. Google no longer supports the old
manual copy/paste out-of-band flow for this use case. music2bb requests offline
access with the `https://www.googleapis.com/auth/youtube` scope and verifies the
granted scope before saving credentials.

Logout deletes only the local credential file. It does not revoke the grant in
the Google account. Revoke the app from the Google account's security settings
when remote revocation is desired.

Collection selectors accept a playlist ID or an exact title. If more than one
owned playlist has that title, use the playlist ID. New playlists default to
private; `private`, `public`, and `unlisted` are supported.

## Quota and write behavior

YouTube currently charges 100 quota units for `search.list`, one unit for the
`videos.list` enrichment request, one unit for list methods, and 50 units for
playlist creation or each playlist-item insertion. music2bb's per-song remote
request budget counts quota-limited search calls, not the enrichment request.
The default remains four search calls per song. See Google's current
[quota calculator](https://developers.google.com/youtube/v3/determine_quota_cost)
before a large conversion.

Search uses `search.list` followed by one ordered `videos.list` enrichment per
page. Pages are cached for seven days when non-empty and one hour when empty.
The cache key includes the opaque page token, page size, region, relevance
language, and safe-search policy. API keys are never included in cache data or
error messages.

Before writing, music2bb lists the destination playlist and skips videos that
are already present. It deduplicates reviewed matches by video ID, keeps the
first source occurrence, and inserts remaining videos sequentially. After an
ambiguous transport, 429, or server error it reads playlist membership before
retrying. A retry occurs only when reconciliation succeeds and proves the video
absent; failed reconciliation stops as an unresolved write so a possibly
successful request is never repeated. A reconciled insertion is recorded as
written; a pre-existing video is recorded as skipped. The batch stops at the
first unresolved failure so later videos cannot overtake it.
Ambiguous playlist creation follows the same rule: a retry is allowed only
after listing succeeds and proves that no new matching playlist exists.

## State and canaries

The versioned token is stored atomically at
`<config-dir>/credentials/youtube-oauth.json`. The directory is mode `0700` and
the file is mode `0600` on platforms that support Unix permissions. Refreshed
tokens replace the file atomically. Search cache entries live below
`<cache-dir>/search/v2/youtube/`; target-isolated conversion state lives below
`<config-dir>/conversions/v2/youtube/` and
`<config-dir>/decisions/v2/youtube/`.
`music2bb cache status` includes this directory, while
`music2bb cache clear --search` and `--all` clear it with the other search
caches.

Normal tests never use credentials or the network. The read-only search canary
is separately opt-in:

```bash
MUSIC2BB_RUN_YOUTUBE_CANARY=1 \
  go test -tags='live youtube' ./internal/youtube
```

Stored-credential playlist listing has its own opt-in authenticated canary. It
does not create or modify playlists:

```bash
MUSIC2BB_RUN_YOUTUBE_AUTH_CANARY=1 \
MUSIC2BB_YOUTUBE_OAUTH_CREDENTIAL_FILE='/path/to/youtube-oauth.json' \
  go test -tags='authenticated youtube' ./internal/youtube
```

Real playlist creation and mutation are never part of the normal or read-only
acceptance suite.
