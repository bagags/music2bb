# Keyword profiles

A keyword profile is one complete TOML file containing personal Bilibili
candidate filtering and preference rules. Profiles do not inherit from one
another and do not change the matching algorithm. The matching algorithm is
selected separately with standard mode (the default) or `--classical`.

## Location and selection

Profiles are stored under the resolved configuration directory:

```text
<config-dir>/profiles/default.toml
<config-dir>/profiles/<name>.toml
```

`default.toml` is created atomically from the embedded resource when it is
missing. No custom profile is created automatically. Select one with
`--profile <name>`; pass only the filename stem, not `.toml`. A profile name
must be one safe filename made from Unicode letters or numbers plus `-`, `_`,
and `.`. Paths, `.`/`..`, trailing dots, Windows device names, whitespace,
control characters, and a `.toml` suffix are rejected.

The former `b.txt`, `w.txt`, and `w-up.txt` files are completely inactive.
They are not read, migrated, or deleted.

## CLI management

Use the profile commands to discover the resolved directory and move complete
TOML profiles between installations:

```text
music2bb profiles list [--config-dir DIR]
music2bb profiles import FILE [--name NAME] [--force] [--config-dir DIR]
music2bb profiles export NAME [--output FILE] [--force] [--config-dir DIR]
```

`profiles list` reports each name, full path, default marker, and validation
status in deterministic order. Invalid TOML files remain visible as `invalid`
so they can be found and repaired.

Import accepts one `.toml` file. Its filename stem becomes the profile name
unless `--name` is provided. The complete TOML grammar and profile schema,
including the version, allowed fields, weights, and regular expressions, are
validated before the destination is opened. An invalid import therefore never
creates or replaces a profile. Existing profiles, including `default`, require
`--force` and are replaced with an atomic file operation.

Export validates the stored profile and preserves its exact TOML bytes. Without
`--output`, `<name>.toml` is written to the current user's Downloads directory:
`%USERPROFILE%\Downloads` on Windows, `~/Downloads` on macOS, and the XDG user
Downloads directory with `~/Downloads` fallback on Linux. `--output` selects an
exact file path. Existing export files require `--force`.

## Schema

Only `version`, `whitelist`, `blacklist`, `boost`, `penalty`, `uploader`, and
`regex` are allowed at the top level. Unknown fields, including unknown fields
inside a `[[regex]]` entry, are errors. `version` is required and must be `1`.

```toml
version = 1

whitelist = []
blacklist = ["翻唱", "伴奏", "cover"]

[boost]
"官方" = 15
"MV" = 15

[penalty]
"现场" = 20

[uploader]
"HOYO-MiX" = 60

[[regex]]
pattern = '(?i)official\s+audio'
action = "boost"
weight = 20

[[regex]]
pattern = '合集|排行榜'
action = "blacklist"
```

Weights may be TOML integers or decimals. Every weight must be finite and
satisfy `0 < weight <= 100`.

## Candidate text and literal rules

Ordinary whitelist, blacklist, boost, and penalty keywords match the combined
video title, description, and tags. Matching is a case-insensitive literal
substring test; regex metacharacters in an ordinary keyword have no special
meaning. A keyword containing exactly one Unicode character matches only when
both adjacent positions are non-word boundaries. Letters, numbers, and `_` are
word characters, so `音` matches `"音 track"` but not `"音乐"`.

Each configured rule can affect a candidate at most once even if the matching
text contains it repeatedly. The same literal may appear in both `[boost]` and
`[penalty]`; both rules apply and produce their net value.

## Regular expressions

`pattern` uses Go regular-expression syntax. Regex matching is case-sensitive
unless the pattern includes a flag such as `(?i)`. Supported actions are:

- `boost` and `penalty`, which require `weight`.
- `whitelist` and `blacklist`, which must not provide `weight`.

Invalid patterns, actions, or weight combinations reject the entire profile.
A regex is tested once against the same combined title, description, and tags.

## Filtering order

Blacklist rules run first. A candidate matching any literal or regex blacklist
rule is removed immediately. If both blacklist and whitelist rules match,
blacklist wins.

When both the literal whitelist and regex whitelist are empty, the whitelist
gate is disabled. Otherwise, a candidate must match at least one literal or
regex whitelist rule.

These gates constrain automatic matching and manual candidate-search results.
An explicit BVID selection and a previously saved manual select/skip decision
bypass the gates.

## Preference and uploader scores

The preference component is:

```text
PreferenceScore = clamp(sum(matching boosts) - sum(matching penalties), -100, 100)
```

The five built-in mode weights are:

| Mode | Title | Artist | Preference | Popularity | Uploader |
|---|---:|---:|---:|---:|---:|
| standard | 40 | 25 | 20 | 10 | 5 |
| classical | 55 | 10 | 20 | 10 | 5 |

Custom public `MatchWeights` values remain finite, non-negative relative
weights with at least one positive value; the engine normalizes them per call.

`[uploader]` performs an exact, case-sensitive uploader-name lookup. A matching
configured value directly becomes `UploaderScore`; verification does not add a
bonus. Without an override, a verified uploader receives `40` and any other
uploader receives `0`.

There is no Official score or official-name heuristic. Text such as `官方` or
`official` has an effect only when a profile explicitly configures it.

## Loading, caching, and errors

An Engine reads, strictly parses, validates, and compiles a profile on its first
successful use. That immutable snapshot is reused by later match and candidate
search calls in the same Engine, even if the underlying file changes. Restart
the process to pick up edits. Failed loads are not cached, so a corrected file
can be retried.

`Engine.ResolveKeywordProfile` performs the same resolution and returns the
canonical name plus the SHA-256 of the original TOML text. Filesystem profiles
and `WithStorage` profiles use the same parser and validation rules.

A missing file, unsafe name, TOML parse error, unknown field, wrong version,
invalid weight, or invalid regex is reported as public `ErrorInvalidInput`.
The CLI resolves the profile before playlist network access, login, Bilibili
search, or checkpoint recovery.

Search cache entries contain unscored videos, so they may be reused across
profiles. Conversion checkpoints record mode, canonical profile name, and raw
TOML SHA-256. A changed fingerprint—or an older checkpoint without one—drops
automatic outcomes while keeping cross-playlist manual decisions and favorite
write receipts.
